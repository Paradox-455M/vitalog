package handler

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/vitalog/backend/internal/middleware"
	"github.com/vitalog/backend/internal/model"
	"github.com/vitalog/backend/internal/observability"
	"github.com/vitalog/backend/internal/repository"
	"github.com/vitalog/backend/internal/service"
	"github.com/vitalog/backend/internal/storage"
)

// extractionConcurrency is the max number of simultaneous analyser calls (M3).
const extractionConcurrency = 10

// freeTierMaxDocuments is the max non-deleted documents for non-pro plans; keep aligned with frontend FREE_TIER_MAX_DOCUMENTS.
const freeTierMaxDocuments = 3

// asyncStarts remembers when each async extraction began, so the callback can log
// its total duration. Package-level because Upload and Extract use separate handlers.
var asyncStarts sync.Map // document ID -> time.Time

const errCodeFreeUploadLimit = "free_upload_limit"

var spacedDash = regexp.MustCompile(`\s*-\s*`)

// isoTimeSeparator matches the "T" between an ISO date and its time.
var isoTimeSeparator = regexp.MustCompile(`^(\s*\d{4}-\d{2}-\d{2})T`)

var unsafeFilenameChars = regexp.MustCompile(`[^a-zA-Z0-9._\- ]`)

type DocumentHandler struct {
	docRepo     *repository.DocumentRepository
	hvRepo      *repository.HealthValueRepository
	profileRepo *repository.ProfileRepository
	familyRepo  *repository.FamilyRepository
	notifRepo   *repository.NotificationRepository
	storage     *storage.SupabaseStorage
	analyserSvc *service.AnalyserService
	cryptoSvc   interface {
		Encrypt(ctx context.Context, userID uuid.UUID, plaintext []byte) ([]byte, error)
		Decrypt(ctx context.Context, userID uuid.UUID, ciphertext []byte) ([]byte, error)
	}
	extractionSem   chan struct{} // bounded goroutine pool for analyser calls
	serverCtx       context.Context
	callbackBaseURL string // base URL of this server, used to build analyser callback URLs
	callbackSecret  string // HMAC key for signing/verifying callback tokens
	staleMinutes    int    // minutes before a stuck "processing" doc is marked failed (0 = disabled)
	slams           int    // extraction SLA in milliseconds; breaches are logged as warnings
}

func NewDocumentHandler(
	serverCtx context.Context,
	docRepo *repository.DocumentRepository,
	hvRepo *repository.HealthValueRepository,
	profileRepo *repository.ProfileRepository,
	familyRepo *repository.FamilyRepository,
	notifRepo *repository.NotificationRepository,
	storage *storage.SupabaseStorage,
	analyserSvc *service.AnalyserService,
	cryptoSvc interface {
		Encrypt(ctx context.Context, userID uuid.UUID, plaintext []byte) ([]byte, error)
		Decrypt(ctx context.Context, userID uuid.UUID, ciphertext []byte) ([]byte, error)
	},
	callbackBaseURL, callbackSecret string,
	staleMinutes, slams int,
) *DocumentHandler {
	h := &DocumentHandler{
		docRepo:         docRepo,
		hvRepo:          hvRepo,
		profileRepo:     profileRepo,
		familyRepo:      familyRepo,
		notifRepo:       notifRepo,
		storage:         storage,
		analyserSvc:     analyserSvc,
		cryptoSvc:       cryptoSvc,
		extractionSem:   make(chan struct{}, extractionConcurrency),
		serverCtx:       serverCtx,
		callbackBaseURL: callbackBaseURL,
		callbackSecret:  callbackSecret,
		staleMinutes:    staleMinutes,
		slams:           slams,
	}
	if staleMinutes > 0 {
		go h.startStaleDetector()
	}
	return h
}

func (h *DocumentHandler) Upload(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	if userID == "" {
		respondError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	userUUID, err := uuid.Parse(userID)
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid user id")
		return
	}

	if err := h.profileRepo.EnsureExists(r.Context(), userUUID); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to ensure profile")
		return
	}

	profile, err := h.profileRepo.GetByID(r.Context(), userUUID)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to load profile")
		return
	}
	if profile.Plan != "pro" {
		count, err := h.profileRepo.GetDocumentCount(r.Context(), userUUID)
		if err != nil {
			respondError(w, http.StatusInternalServerError, "failed to count documents")
			return
		}
		if count >= freeTierMaxDocuments {
			respondCodedError(w, http.StatusForbidden,
				fmt.Sprintf("Free plan allows up to %d reports. Upgrade to Pro for unlimited uploads.", freeTierMaxDocuments),
				errCodeFreeUploadLimit)
			return
		}
	}

	if err := r.ParseMultipartForm(20 << 20); err != nil {
		respondError(w, http.StatusBadRequest, "file too large or invalid form")
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		respondError(w, http.StatusBadRequest, "missing file")
		return
	}
	defer file.Close()

	fileData, err := io.ReadAll(file)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to read file")
		return
	}

	// C4: Validate actual file content against magic bytes before trusting the extension.
	if err := validateMagicBytes(fileData); err != nil {
		respondError(w, http.StatusBadRequest, err.Error())
		return
	}

	contentType := header.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	encryptedData, err := h.cryptoSvc.Encrypt(r.Context(), userUUID, fileData)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to encrypt file")
		return
	}

	ext := getExtension(header.Filename, contentType)
	fileID := uuid.New()
	storagePath := userID + "/" + fileID.String() + ext

	if err := h.storage.Upload("documents", storagePath, encryptedData, "application/octet-stream"); err != nil {
		respondError(w, http.StatusInternalServerError, "failed to upload file")
		return
	}

	var familyMemberID *uuid.UUID
	if fmID := r.FormValue("family_member_id"); fmID != "" {
		parsed, err := uuid.Parse(fmID)
		if err != nil {
			respondError(w, http.StatusBadRequest, "invalid family_member_id")
			return
		}
		if _, err := h.familyRepo.GetByID(r.Context(), userUUID, parsed); err != nil {
			respondError(w, http.StatusForbidden, "family member not found or not owned by you")
			return
		}
		familyMemberID = &parsed
	}

	doc := &model.Document{
		OwnerID:        userUUID,
		FamilyMemberID: familyMemberID,
		StoragePath:    "documents/" + storagePath,
		FileName:       sanitizeFilename(header.Filename), // M2: strip unsafe chars
		FileType:       &contentType,
	}

	if err := h.docRepo.Create(r.Context(), doc); err != nil {
		h.storage.Delete("documents", storagePath)
		respondError(w, http.StatusInternalServerError, "failed to create document")
		return
	}
	slog.Info("upload accepted", "doc_id", doc.ID, "user_id", userUUID, "content_type", contentType, "bytes", len(fileData))
	observability.Publish("info", "upload_accepted", map[string]any{
		"doc_id":       doc.ID.String(),
		"user_id":      userUUID.String(),
		"content_type": contentType,
		"bytes":        len(fileData),
	})

	// Single extraction trigger for this document (clients should not also POST /extract unless retrying).
	slog.Info("extraction queued", "doc_id", doc.ID)
	observability.Publish("info", "extraction_queued", map[string]any{
		"doc_id": doc.ID.String(),
	})
	go h.runExtraction(doc, fileData)

	respondJSON(w, http.StatusCreated, doc)
}

func (h *DocumentHandler) List(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	if userID == "" {
		respondError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	userUUID, err := uuid.Parse(userID)
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid user id")
		return
	}

	q := r.URL.Query()
	filter := &model.DocumentsFilter{}

	if fmID := q.Get("family_member_id"); fmID != "" {
		parsed, err := uuid.Parse(fmID)
		if err != nil {
			respondError(w, http.StatusBadRequest, "invalid family_member_id")
			return
		}
		if _, err := h.familyRepo.GetByID(r.Context(), userUUID, parsed); err != nil {
			respondError(w, http.StatusForbidden, "family member not found or not owned by you")
			return
		}
		filter.FamilyMemberID = &parsed
	}
	if docType := q.Get("document_type"); docType != "" {
		filter.DocumentType = &docType
	}
	if status := q.Get("status"); status != "" {
		filter.Status = &status
	}
	if fromDate := q.Get("from_date"); fromDate != "" {
		if t, err := time.Parse("2006-01-02", fromDate); err == nil {
			filter.FromDate = &t
		}
	}
	if toDate := q.Get("to_date"); toDate != "" {
		if t, err := time.Parse("2006-01-02", toDate); err == nil {
			filter.ToDate = &t
		}
	}
	if search := q.Get("search"); search != "" {
		filter.Search = &search
	}
	if lab := q.Get("lab"); lab != "" {
		filter.LabName = &lab
	}
	if limitStr := q.Get("limit"); limitStr != "" {
		if n, err := strconv.Atoi(limitStr); err == nil && n > 0 {
			filter.Limit = n
		}
	}
	if offsetStr := q.Get("offset"); offsetStr != "" {
		if n, err := strconv.Atoi(offsetStr); err == nil && n >= 0 {
			filter.Offset = n
		}
	}

	items, total, err := h.docRepo.List(r.Context(), userUUID, filter, h.hvRepo)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to fetch documents")
		return
	}

	limit := filter.Limit
	if limit == 0 {
		limit = 20
	}
	// Lists send only the summary of each explanation unless the caller needs the findings.
	if q.Get("include") != "findings" {
		for i := range items {
			items[i].ExplanationText = summaryOnly(items[i].ExplanationText)
		}
	}

	SetCacheControl(w, "no-store")
	respondJSON(w, http.StatusOK, model.PaginatedDocuments{
		Items:  items,
		Total:  total,
		Limit:  limit,
		Offset: filter.Offset,
	})
}

func (h *DocumentHandler) ListLabs(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	if userID == "" {
		respondError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	userUUID, err := uuid.Parse(userID)
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid user id")
		return
	}

	labs, err := h.docRepo.GetLabNames(r.Context(), userUUID)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to fetch lab names")
		return
	}

	respondJSON(w, http.StatusOK, labs)
}

func (h *DocumentHandler) Get(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	if userID == "" {
		respondError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	userUUID, err := uuid.Parse(userID)
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid user id")
		return
	}

	docID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid document id")
		return
	}

	doc, err := h.docRepo.GetByID(r.Context(), userUUID, docID)
	if err != nil {
		respondError(w, http.StatusNotFound, "document not found")
		return
	}

	healthValues, err := h.hvRepo.GetByDocumentID(r.Context(), userUUID, docID)
	if err != nil {
		healthValues = []model.HealthValue{}
	}

	result := model.DocumentWithHealthValues{
		Document:     *doc,
		HealthValues: healthValues,
	}

	SetCacheControl(w, "no-store")
	respondJSON(w, http.StatusOK, result)
}

// DownloadFile fetches the encrypted file from storage, decrypts it in-flight,
// and streams the plaintext to the client. Replaces signed-URL approach so that
// ciphertext blobs are never served directly to browsers.
func (h *DocumentHandler) DownloadFile(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	if userID == "" {
		respondError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	userUUID, err := uuid.Parse(userID)
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid user id")
		return
	}

	docID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid document id")
		return
	}

	doc, err := h.docRepo.GetByID(r.Context(), userUUID, docID)
	if err != nil {
		respondError(w, http.StatusNotFound, "document not found")
		return
	}

	// Path traversal guard: storage path must belong to this user.
	expectedPrefix := "documents/" + userID + "/"
	if !strings.HasPrefix(doc.StoragePath, expectedPrefix) {
		respondError(w, http.StatusForbidden, "invalid storage path")
		return
	}

	objectPath := strings.TrimPrefix(doc.StoragePath, "documents/")
	encryptedData, err := h.storage.Download("documents", objectPath)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to fetch file")
		return
	}

	plaintext, err := h.cryptoSvc.Decrypt(r.Context(), userUUID, encryptedData)
	if err != nil {
		slog.Error("file decrypt failed", "doc_id", docID, "error", err)
		respondError(w, http.StatusInternalServerError, "failed to decrypt file")
		return
	}

	contentType := "application/octet-stream"
	if doc.FileType != nil && *doc.FileType != "" {
		contentType = *doc.FileType
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, doc.FileName))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(plaintext)
}

func (h *DocumentHandler) Delete(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	if userID == "" {
		respondError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	userUUID, err := uuid.Parse(userID)
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid user id")
		return
	}

	docID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid document id")
		return
	}

	if err := h.docRepo.SoftDelete(r.Context(), userUUID, docID); err != nil {
		respondError(w, http.StatusNotFound, "document not found")
		return
	}

	respondJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (h *DocumentHandler) ListHealthValues(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	if userID == "" {
		respondError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	userUUID, err := uuid.Parse(userID)
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid user id")
		return
	}

	filter := &model.HealthValuesFilter{}

	if fmID := r.URL.Query().Get("family_member_id"); fmID != "" {
		parsed, err := uuid.Parse(fmID)
		if err != nil {
			respondError(w, http.StatusBadRequest, "invalid family_member_id")
			return
		}
		if _, err := h.familyRepo.GetByID(r.Context(), userUUID, parsed); err != nil {
			respondError(w, http.StatusForbidden, "family member not found or not owned by you")
			return
		}
		filter.FamilyMemberID = &parsed
	}

	filter.FlaggedOnly = r.URL.Query().Get("flagged") == "true"

	if canonical := r.URL.Query().Get("canonical_name"); canonical != "" {
		filter.CanonicalName = &canonical
	}

	if fromDate := r.URL.Query().Get("from_date"); fromDate != "" {
		if t, err := time.Parse("2006-01-02", fromDate); err == nil {
			filter.FromDate = &t
		}
	}

	if toDate := r.URL.Query().Get("to_date"); toDate != "" {
		if t, err := time.Parse("2006-01-02", toDate); err == nil {
			filter.ToDate = &t
		}
	}

	values, err := h.hvRepo.ListByUser(r.Context(), userUUID, filter)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to fetch health values")
		return
	}

	if values == nil {
		values = []model.HealthValue{}
	}

	SetCacheControl(w, "private, max-age=30")
	respondJSON(w, http.StatusOK, values)
}

func (h *DocumentHandler) Timeline(w http.ResponseWriter, r *http.Request) {
	userID := middleware.GetUserID(r.Context())
	if userID == "" {
		respondError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	userUUID, err := uuid.Parse(userID)
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid user id")
		return
	}

	canonicalName := chi.URLParam(r, "canonical_name")
	if canonicalName == "" || len(canonicalName) > 100 {
		respondError(w, http.StatusBadRequest, "invalid or missing canonical_name")
		return
	}

	var familyMemberID *uuid.UUID
	if fmID := r.URL.Query().Get("family_member_id"); fmID != "" {
		parsed, err := uuid.Parse(fmID)
		if err != nil {
			respondError(w, http.StatusBadRequest, "invalid family_member_id")
			return
		}
		if _, err := h.familyRepo.GetByID(r.Context(), userUUID, parsed); err != nil {
			respondError(w, http.StatusForbidden, "family member not found or not owned by you")
			return
		}
		familyMemberID = &parsed
	}

	timeline, err := h.hvRepo.GetTimeline(r.Context(), userUUID, canonicalName, familyMemberID)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to fetch timeline")
		return
	}

	respondJSON(w, http.StatusOK, timeline)
}

// markFailed sets extraction_status to "failed" using a fresh context so it
// succeeds even when the main extraction ctx has already expired.
func (h *DocumentHandler) markFailed(ownerID, docID uuid.UUID, reason string) {
	asyncStarts.Delete(docID)
	cleanCtx, cancel := context.WithTimeout(h.serverCtx, 10*time.Second)
	defer cancel()
	_ = h.docRepo.UpdateStatus(cleanCtx, ownerID, docID, model.ExtractionStatusFailed)
	observability.Publish("error", "extraction_status_changed", map[string]any{
		"doc_id": docID.String(),
		"status": "failed",
		"reason": reason,
	})
	sentry.WithScope(func(scope *sentry.Scope) {
		scope.SetTag("doc_id", docID.String())
		scope.SetTag("owner_id", ownerID.String())
		sentry.CaptureMessage(fmt.Sprintf("extraction failed: %s", reason))
	})
	if h.notifRepo != nil {
		docIDCopy := docID
		_ = h.notifRepo.Create(cleanCtx, ownerID, "extraction_failed",
			"Report processing failed",
			"We couldn't process your report — your file is safe. Tap to retry.",
			&docIDCopy, nil)
	}
}

// startStaleDetector runs every 5 minutes and marks documents stuck in "processing"
// for longer than h.staleMinutes as failed.
func (h *DocumentHandler) startStaleDetector() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-h.serverCtx.Done():
			return
		case <-ticker.C:
			stale, err := h.docRepo.ListStaleProcessing(h.serverCtx, time.Duration(h.staleMinutes)*time.Minute)
			if err != nil {
				slog.Error("stale detector: query failed", "error", err)
				continue
			}
			for _, doc := range stale {
				slog.Warn("stale detector: marking failed", "doc_id", doc.ID, "owner_id", doc.OwnerID)
				h.markFailed(doc.OwnerID, doc.ID, "processing_timeout")
			}
		}
	}
}

// makeCallbackURL builds a signed URL the analyser will POST results back to.
func (h *DocumentHandler) makeCallbackURL(docID, ownerID uuid.UUID) string {
	mac := hmac.New(sha256.New, []byte(h.callbackSecret))
	mac.Write([]byte(docID.String() + ":" + ownerID.String()))
	token := hex.EncodeToString(mac.Sum(nil))
	return fmt.Sprintf("%s/internal/extraction-callback?doc_id=%s&owner_id=%s&token=%s",
		h.callbackBaseURL, docID, ownerID, token)
}

// persistExtractionResult saves health values, updates the document, and emits notifications.
// Shared between the sync extraction path and the async callback receiver.
func (h *DocumentHandler) persistExtractionResult(ctx context.Context, doc *model.Document, result *service.PipelineResult) {
	log := slog.With("doc_id", doc.ID, "owner_id", doc.OwnerID)

	// A date we cannot read stays empty on the document. Health values require one
	// for the timeline, so they fall back to the current date.
	reportDatePtr := parseReportDate(result.Layer1.PatientInfo.ReportDate, time.Now())
	reportDate := time.Now()
	if reportDatePtr != nil {
		reportDate = *reportDatePtr
	}

	var healthValues []model.HealthValue
	for _, finding := range result.Layer2.Findings {
		if finding.Value == nil {
			continue
		}
		referenceLow, referenceHigh := parseRangeBounds(finding.ReferenceRange)
		isFlagged := finding.Status == "flagged"
		if !isFlagged {
			isFlagged = service.ComputeIsFlagged(*finding.Value, referenceLow, referenceHigh)
		}
		var unit *string
		if finding.Unit != "" {
			unit = &finding.Unit
		}
		healthValues = append(healthValues, model.HealthValue{
			DocumentID:     doc.ID,
			FamilyMemberID: doc.FamilyMemberID,
			CanonicalName:  service.NormalizeCanonicalName(finding.CanonicalName),
			DisplayName:    finding.DisplayName,
			Value:          *finding.Value,
			Unit:           unit,
			ReferenceLow:   referenceLow,
			ReferenceHigh:  referenceHigh,
			IsFlagged:      isFlagged,
			ReportDate:     reportDate,
		})
	}

	// A photo with nothing readable must fail visibly, not show as "all clear".
	if len(healthValues) == 0 && doc.FileType != nil && strings.HasPrefix(strings.ToLower(*doc.FileType), "image/") {
		h.markFailed(doc.OwnerID, doc.ID, "no_values_in_image")
		return
	}

	// Flag values where the delta vs the previous report exceeds 15% (CLAUDE.md rule #3).
	saveStart := time.Now()
	var names []string
	for _, hv := range healthValues {
		if !hv.IsFlagged { // the rest are already flagged by reference range
			names = append(names, hv.CanonicalName)
		}
	}
	previous, err := h.hvRepo.GetPreviousValues(ctx, doc.OwnerID, names, doc.FamilyMemberID, reportDate)
	if err != nil {
		log.Warn("extraction: previous values unavailable, skipping trend flags", "error", err)
	}
	for i, hv := range healthValues {
		if prev := previous[hv.CanonicalName]; !hv.IsFlagged && prev != 0 {
			healthValues[i].IsFlagged = math.Abs((hv.Value-prev)/prev)*100 > 15
		}
	}

	if err := h.hvRepo.CreateBatch(ctx, doc.OwnerID, healthValues); err != nil {
		log.Error("extraction: failed to save health values", "error", err)
		h.markFailed(doc.OwnerID, doc.ID, "health_values_save_failed")
		return
	}

	explanationPayload, _ := json.Marshal(result.Layer2)
	explanation := string(explanationPayload)
	docType := inferDocumentType(result, doc.FileType)

	if err := h.docRepo.UpdateExtraction(ctx, doc.OwnerID, doc.ID, &docType, result.Layer1.PatientInfo.LabName, reportDatePtr, explanation); err != nil {
		log.Error("extraction: failed to update document", "error", err)
		h.markFailed(doc.OwnerID, doc.ID, "update_extraction_failed")
		return
	}
	observability.Publish("info", "extraction_status_changed", map[string]any{
		"doc_id":        doc.ID.String(),
		"status":        "complete",
		"health_values": len(healthValues),
	})

	log.Info("extraction: timing", "stage", "save", "ms", time.Since(saveStart).Milliseconds())
	h.emitExtractionNotifications(ctx, doc, healthValues, result.Layer1.PatientInfo.LabName)
	log.Info("extraction: complete", "health_values", len(healthValues))
	observability.Publish("info", "extraction_completed", map[string]any{
		"doc_id":        doc.ID.String(),
		"health_values": len(healthValues),
	})
}

// runExtraction calls the analyser and persists results. fileBytes is the plaintext
// file when the caller already has it (a new upload); nil means fetch it from storage.
// Called in a goroutine — all errors are logged, never returned.
func (h *DocumentHandler) runExtraction(doc *model.Document, fileBytes []byte) {
	// M3: Acquire bounded semaphore to cap concurrent analyser calls.
	select {
	case h.extractionSem <- struct{}{}:
	default:
		slog.Warn("extraction: semaphore full, dropping", "doc_id", doc.ID)
		h.markFailed(doc.OwnerID, doc.ID, "semaphore_full")
		return
	}
	defer func() { <-h.extractionSem }()

	// 20-minute budget: local LLMs (e.g. Ollama) can take 10+ minutes per report.
	ctx, cancel := context.WithTimeout(h.serverCtx, 20*time.Minute)
	defer cancel()

	log := slog.With("doc_id", doc.ID, "owner_id", doc.OwnerID)
	log.Info("extraction: starting")
	extractionStart := time.Now()
	observability.Publish("info", "extraction_started", map[string]any{
		"doc_id":   doc.ID.String(),
		"owner_id": doc.OwnerID.String(),
	})

	if fileBytes == nil {
		downloadStart := time.Now()
		objectPath := strings.TrimPrefix(doc.StoragePath, "documents/")
		encryptedBytes, err := h.storage.Download("documents", objectPath)
		if err != nil {
			log.Error("extraction: download failed", "error", err)
			h.markFailed(doc.OwnerID, doc.ID, "download_failed")
			return
		}
		log.Info("extraction: timing", "stage", "download", "ms", time.Since(downloadStart).Milliseconds())

		decryptStart := time.Now()
		fileBytes, err = h.cryptoSvc.Decrypt(ctx, doc.OwnerID, encryptedBytes)
		if err != nil {
			log.Error("extraction: decrypt failed", "error", err)
			h.markFailed(doc.OwnerID, doc.ID, "decrypt_failed")
			return
		}
		log.Info("extraction: timing", "stage", "decrypt", "ms", time.Since(decryptStart).Milliseconds())
	}

	if err := h.docRepo.UpdateStatus(ctx, doc.OwnerID, doc.ID, model.ExtractionStatusProcessing); err != nil {
		log.Error("extraction: failed to set processing status", "error", err)
	} else {
		observability.Publish("info", "extraction_status_changed", map[string]any{
			"doc_id": doc.ID.String(),
			"status": "processing",
		})
	}

	// Prefer async path: the analyser processes in the background and POSTs back to our
	// callback endpoint when done, freeing this goroutine immediately.
	if h.callbackBaseURL != "" && h.callbackSecret != "" {
		callbackURL := h.makeCallbackURL(doc.ID, doc.OwnerID)
		log.Info("extraction: handing off to analyser async")
		observability.Publish("info", "analyser_async_queued", map[string]any{"doc_id": doc.ID.String()})
		asyncStarts.Store(doc.ID, extractionStart) // before the call: the callback can arrive first
		asyncErr := h.analyserSvc.AnalyzeFileAsync(ctx, doc.FileName, fileBytes, callbackURL)
		if asyncErr == nil {
			// Goroutine done — the callback handler will call persistExtractionResult.
			return
		}
		asyncStarts.Delete(doc.ID)
		if errors.Is(asyncErr, service.ErrAnalyserBusy) {
			// Falling back to the sync endpoint would bypass the analyser's limit.
			h.markFailed(doc.OwnerID, doc.ID, "analyser_busy")
			return
		}
		log.Warn("extraction: async endpoint unavailable, falling back to sync")
		observability.Publish("warn", "analyser_async_fallback", map[string]any{"doc_id": doc.ID.String()})
	}

	log.Info("extraction: analyser call starting")
	observability.Publish("info", "analyser_call_started", map[string]any{
		"doc_id": doc.ID.String(),
	})
	analyserStart := time.Now()
	result, err := h.analyserSvc.AnalyzeFile(ctx, doc.FileName, fileBytes)
	log.Info("extraction: timing", "stage", "analyser", "ms", time.Since(analyserStart).Milliseconds())
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			log.Error("extraction: analyser timed out", "timeout", "20m")
			observability.Publish("error", "analyser_call_failed", map[string]any{
				"doc_id": doc.ID.String(),
				"reason": "timeout_20m",
			})
		} else {
			log.Error("extraction: analyser failed", "error", err)
			observability.Publish("error", "analyser_call_failed", map[string]any{
				"doc_id": doc.ID.String(),
				"error":  err.Error(),
			})
		}
		h.markFailed(doc.OwnerID, doc.ID, "analyser_failed")
		return
	}
	log.Info("extraction: analyser returned", "findings", len(result.Layer2.Findings))
	observability.Publish("info", "analyser_call_completed", map[string]any{
		"doc_id":   doc.ID.String(),
		"findings": len(result.Layer2.Findings),
	})

	elapsed := time.Since(extractionStart)
	slog.Info("extraction: analyser completed", "doc_id", doc.ID, "elapsed_ms", elapsed.Milliseconds())
	if h.slams > 0 && elapsed.Milliseconds() > int64(h.slams) {
		observability.Publish("warn", "extraction_sla_breach", map[string]any{
			"doc_id":     doc.ID.String(),
			"elapsed_ms": elapsed.Milliseconds(),
			"sla_ms":     h.slams,
		})
	}
	h.persistExtractionResult(ctx, doc, result)
	log.Info("extraction: timing", "stage", "total", "ms", time.Since(extractionStart).Milliseconds())
}

// summaryOnly reduces a stored explanation to {"summary": ...}. Text that is not
// JSON with a summary is dropped; clients then show their default line.
func summaryOnly(explanation *string) *string {
	if explanation == nil {
		return nil
	}
	var parsed struct {
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal([]byte(*explanation), &parsed); err != nil || parsed.Summary == "" {
		return nil
	}
	out, err := json.Marshal(parsed)
	if err != nil {
		return nil
	}
	s := string(out)
	return &s
}

// emitExtractionNotifications creates in-app rows according to user notification preferences.
func (h *DocumentHandler) emitExtractionNotifications(
	ctx context.Context,
	doc *model.Document,
	healthValues []model.HealthValue,
	labName *string,
) {
	if h.notifRepo == nil {
		return
	}
	raw, err := h.profileRepo.GetNotificationPreferencesJSON(ctx, doc.OwnerID)
	if err != nil {
		return
	}
	prefs, err := model.ParseNotificationPreferences(raw)
	if err != nil {
		return
	}
	docID := doc.ID
	fileLabel := doc.FileName
	lab := ""
	if labName != nil {
		lab = strings.TrimSpace(*labName)
	}

	var kind, title, body string
	if doc.FamilyMemberID != nil {
		if prefs.FamilyUpdates {
			kind = "family"
			memberName := "a family member"
			if h.familyRepo != nil {
				if m, err := h.familyRepo.GetByID(ctx, doc.OwnerID, *doc.FamilyMemberID); err == nil {
					memberName = m.Name
				}
			}
			title = "New report for " + memberName
			if lab != "" {
				body = fmt.Sprintf("%s is ready. Lab: %s.", fileLabel, lab)
			} else {
				body = fmt.Sprintf("%s is ready to view.", fileLabel)
			}
		} else if prefs.NewReport {
			kind = "new_report"
			title = "Report processed"
			if lab != "" {
				body = fmt.Sprintf("%s from %s is ready to view.", fileLabel, lab)
			} else {
				body = fmt.Sprintf("%s is ready to view.", fileLabel)
			}
		}
	} else if prefs.NewReport {
		kind = "new_report"
		title = "Report processed"
		if lab != "" {
			body = fmt.Sprintf("Your report %s from %s is ready to view.", fileLabel, lab)
		} else {
			body = fmt.Sprintf("Your report %s is ready to view.", fileLabel)
		}
	}
	if kind != "" {
		_ = h.notifRepo.Create(ctx, doc.OwnerID, kind, title, body, &docID, map[string]any{
			"document_id": docID.String(),
		})
	}

	if !prefs.TrendDetected {
		return
	}
	flagged := 0
	for _, hv := range healthValues {
		if hv.IsFlagged {
			flagged++
		}
	}
	if flagged == 0 {
		return
	}
	tTitle := "Markers need attention"
	tBody := fmt.Sprintf("%d value(s) in this report are outside the reference range.", flagged)
	_ = h.notifRepo.Create(ctx, doc.OwnerID, "trend", tTitle, tBody, &docID, map[string]any{
		"document_id":   docID.String(),
		"flagged_count": flagged,
	})
}

// inferDocumentType uses the analyser result to determine document type, falling back to
// MIME-type heuristics. Images without analyser context are classified as scans.
func inferDocumentType(result *service.PipelineResult, fileType *string) string {
	if result != nil {
		summary := strings.ToLower(result.Layer2.Summary)
		for _, kw := range []string{"scan", "x-ray", "xray", "mri", "ct scan", "ultrasound", "sonography"} {
			if strings.Contains(summary, kw) {
				return "scan"
			}
		}
		for _, kw := range []string{"prescription", "rx ", "tablet", "capsule", "syrup", "dosage"} {
			if strings.Contains(summary, kw) {
				return "prescription"
			}
		}
		// Any findings with recognised blood-test canonical names → blood_test
		if len(result.Layer2.Findings) > 0 {
			return "blood_test"
		}
	}

	if fileType == nil {
		return "other"
	}
	ft := strings.ToLower(*fileType)
	if strings.Contains(ft, "image") {
		return "scan"
	}
	if strings.Contains(ft, "pdf") {
		return "blood_test"
	}
	return "other"
}

// reportDateLayouts are the formats lab reports print. Numeric ones are day first,
// as in India.
var reportDateLayouts = []string{
	"2006-01-02", "2006/01/02",
	"2/1/2006", "2-1-2006", "2.1.2006",
	"2/1/06", "2-1-06",
	"2-Jan-2006", "2/Jan/2006", "2 Jan 2006", "2 Jan, 2006", "2-Jan-06",
	"2 January 2006", "Jan 2, 2006", "January 2, 2006",
}

// parseReportDate reads a printed report date, ignoring any time after it. It
// returns nil for a missing, unreadable or implausible date.
func parseReportDate(raw *string, now time.Time) *time.Time {
	if raw == nil {
		return nil
	}
	fields := strings.Fields(isoTimeSeparator.ReplaceAllString(*raw, "$1 "))
	// Longest prefix first: "2 Jan 2006" spans three fields, "02/01/2006 10:30 AM" one.
	for n := min(len(fields), 3); n > 0; n-- {
		candidate := strings.TrimRight(strings.Join(fields[:n], " "), ",")
		for _, layout := range reportDateLayouts {
			t, err := time.Parse(layout, candidate)
			if err == nil && t.Year() >= 1990 && t.Before(now.AddDate(0, 0, 2)) {
				return &t
			}
		}
	}
	return nil
}

func parseRangeBounds(rangeStr *string) (*float64, *float64) {
	if rangeStr == nil || strings.TrimSpace(*rangeStr) == "" {
		return nil, nil
	}
	s := strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(*rangeStr), "–", "-"), "—", "-")

	s = spacedDash.ReplaceAllString(s, "-") // "12.0 - 15.5 g/dL" -> "12.0-15.5 g/dL"

	var low, high float64
	if _, err := fmt.Sscanf(s, "%f-%f", &low, &high); err == nil {
		return &low, &high
	}
	if strings.HasPrefix(s, "<") {
		if _, err := fmt.Sscanf(strings.TrimPrefix(s, "<"), "%f", &high); err == nil {
			return nil, &high
		}
	}
	if strings.HasPrefix(s, ">") {
		if _, err := fmt.Sscanf(strings.TrimPrefix(s, ">"), "%f", &low); err == nil {
			return &low, nil
		}
	}
	return nil, nil
}

// validateMagicBytes checks the first bytes of the file against known signatures.
// Rejects files that don't match PDF, JPEG, PNG, or WebP magic bytes (C4).
func validateMagicBytes(data []byte) error {
	if len(data) < 4 {
		return fmt.Errorf("file too small")
	}
	switch {
	case bytes.HasPrefix(data, []byte("%PDF")):
		return nil
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return nil // JPEG
	case bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G'}):
		return nil // PNG
	case bytes.HasPrefix(data, []byte("RIFF")) && len(data) >= 12 && bytes.Equal(data[8:12], []byte("WEBP")):
		return nil // WebP
	}
	return fmt.Errorf("unsupported file type: only PDF, JPEG, PNG, and WebP are accepted")
}

// sanitizeFilename strips characters that could cause XSS or path issues (M2).
func sanitizeFilename(name string) string {
	safe := unsafeFilenameChars.ReplaceAllString(name, "_")
	if len(safe) > 255 {
		safe = safe[:255]
	}
	if safe == "" {
		safe = "upload"
	}
	return safe
}

// allowedExtensions is the allowlist of accepted file extensions.
var allowedExtensions = map[string]bool{
	".pdf": true, ".png": true, ".jpg": true, ".jpeg": true, ".webp": true,
}

func getExtension(filename, contentType string) string {
	if idx := strings.LastIndex(filename, "."); idx >= 0 {
		ext := strings.ToLower(filename[idx:])
		// Strip path separators to prevent path traversal in extension.
		ext = strings.ReplaceAll(ext, "/", "")
		ext = strings.ReplaceAll(ext, "\\", "")
		if allowedExtensions[ext] {
			return ext
		}
	}

	switch contentType {
	case "application/pdf":
		return ".pdf"
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	default:
		return ""
	}
}

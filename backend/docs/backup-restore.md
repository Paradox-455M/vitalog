# Backup & Restore Procedure

## Supabase Managed Backups

Supabase Pro/Team plans include:
- **Daily backups** retained for 7 days (PITR on Pro, 30 days on Team)
- **Point-in-time recovery (PITR)** — restore to any second within the retention window

### Triggering a Restore (Supabase Dashboard)
1. Go to **Project → Database → Backups**
2. Select the backup timestamp
3. Click **Restore** — this creates a new project; swap the `DATABASE_URL` in your env to point to it
4. Verify: run `backend/scripts/verify-backup.sh` against the restored URL

### Triggering a Restore (CLI)
```bash
supabase db restore --backup-id <id>   # see supabase db restore --help
```

## Manual pg_dump Snapshot

For a point-in-time schema + data snapshot outside Supabase's managed backups:

```bash
# Schema only (for structure verification)
pg_dump "$DATABASE_URL" --schema-only -f schema-$(date +%Y%m%d).sql

# Full data dump
pg_dump "$DATABASE_URL" -Fc -f vitalog-$(date +%Y%m%d).dump

# Restore from dump
pg_restore "$DATABASE_URL" -d postgres vitalog-YYYYMMDD.dump
```

## Weekly Restore-Test Checklist

Run this checklist once a week (ideally automated via CI):

- [ ] `backend/scripts/verify-backup.sh` exits 0 against production `DATABASE_URL`
- [ ] Supabase Dashboard → Backups shows a backup from within the last 24 hours
- [ ] (Monthly) Perform a full restore to a staging project; verify app boots and data is present
- [ ] Confirm `SENTRY_DSN` is set so restore failures surface as errors

## DPDP / Data Residency Note

Supabase `ap-south-1` (Mumbai) region ensures database data stays in India.
Backups are stored in the same region by Supabase.

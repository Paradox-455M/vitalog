-- Add DPDP consent timestamp and soft-delete support to profiles.
-- consent_given_at: records when the user explicitly consented at signup (DPDP Act 2023).
-- deleted_at: enables 30-day soft-delete window before hard purge.

alter table public.profiles
  add column if not exists consent_given_at timestamptz,
  add column if not exists deleted_at timestamptz;

-- Index for the nightly purge function to find expired soft-deleted profiles efficiently.
create index if not exists profiles_deleted_at_idx on public.profiles (deleted_at)
  where deleted_at is not null;

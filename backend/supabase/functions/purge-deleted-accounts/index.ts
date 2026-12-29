import { createClient } from 'https://esm.sh/@supabase/supabase-js@2'

// Purge accounts soft-deleted more than 30 days ago.
// Scheduled via Supabase cron: run nightly at 02:00 UTC.
// supabase functions deploy purge-deleted-accounts --schedule "0 2 * * *"
Deno.serve(async () => {
  const supabase = createClient(
    Deno.env.get('SUPABASE_URL')!,
    Deno.env.get('SUPABASE_SERVICE_ROLE_KEY')!,
  )

  const cutoff = new Date(Date.now() - 30 * 24 * 60 * 60 * 1000).toISOString()

  const { data: profiles, error: queryError } = await supabase
    .from('profiles')
    .select('id')
    .not('deleted_at', 'is', null)
    .lt('deleted_at', cutoff)

  if (queryError) {
    console.error('purge: query failed', queryError)
    return new Response(JSON.stringify({ error: queryError.message }), { status: 500 })
  }

  if (!profiles || profiles.length === 0) {
    return new Response(JSON.stringify({ purged: 0 }), { status: 200 })
  }

  let purged = 0
  const errors: string[] = []

  for (const profile of profiles) {
    const userId = profile.id

    // 1. List and delete all storage objects for this user
    const { data: objects } = await supabase.storage
      .from('documents')
      .list(userId)

    if (objects && objects.length > 0) {
      const paths = objects.map((o) => `${userId}/${o.name}`)
      await supabase.storage.from('documents').remove(paths)
    }

    // 2. Delete health_values (cascade from documents, but explicit for safety)
    await supabase.from('health_values').delete().eq('document_id',
      supabase.from('documents').select('id').eq('owner_id', userId)
    )

    // 3. Hard-delete the profile row (cascades documents, family_members, notifications)
    const { error: deleteError } = await supabase
      .from('profiles')
      .delete()
      .eq('id', userId)

    if (deleteError) {
      errors.push(`profile ${userId}: ${deleteError.message}`)
      continue
    }

    // 4. Delete the auth user
    const { error: authError } = await supabase.auth.admin.deleteUser(userId)
    if (authError) {
      errors.push(`auth ${userId}: ${authError.message}`)
      continue
    }

    purged++
    console.log(`purged account: ${userId}`)
  }

  return new Response(
    JSON.stringify({ purged, errors: errors.length > 0 ? errors : undefined }),
    { status: 200 },
  )
})

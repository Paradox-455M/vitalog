import { describe, it, expect, vi } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { DashboardPage } from './DashboardPage'
import { api } from '../lib/api'

vi.mock('../components/TopBar', () => ({ TopBar: () => null }))
vi.mock('../components/UploadModal', () => ({ UploadModal: () => null }))
vi.mock('../components/Toast', () => ({ useToast: () => ({ addToast: vi.fn() }) }))
vi.mock('../auth/authContext', () => ({ useAuth: () => ({ user: null }) }))
vi.mock('../hooks/useProfile', () => ({ useProfile: () => ({ profile: null, loading: false }) }))
vi.mock('../hooks/useHealthValues', () => ({ useHealthValues: () => ({ healthValues: [], loading: false }) }))
vi.mock('../contexts/FamilyMemberContext', () => ({ useFamilyMember: () => ({ activeMemberId: null }) }))
vi.mock('../hooks/useDocuments', () => ({
  useDocuments: () => ({
    documents: [
      {
        id: 'doc-1',
        file_name: 'cbc.pdf',
        lab_name: 'Lab',
        report_date: '2026-04-27',
        extraction_status: 'complete',
        explanation_text: null,
        created_at: '2026-04-27T00:00:00Z',
      },
    ],
    loading: false,
  }),
}))
vi.mock('../lib/api', () => ({
  api: {
    documents: { delete: vi.fn().mockResolvedValue({ deleted: true }), list: vi.fn() },
    dashboard: { stats: vi.fn().mockResolvedValue({ report_count: 1, values_tracked: 0, flagged_count: 0 }) },
  },
}))

describe('Dashboard report card', () => {
  it('deletes a report only after confirmation', async () => {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter>
          <DashboardPage />
        </MemoryRouter>
      </QueryClientProvider>,
    )
    fireEvent.click(await screen.findByRole('button', { name: 'Report options' }))
    fireEvent.click(screen.getByRole('menuitem', { name: /delete/i }))
    expect(api.documents.delete).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(api.documents.delete).toHaveBeenCalledWith('doc-1'))
  })
})

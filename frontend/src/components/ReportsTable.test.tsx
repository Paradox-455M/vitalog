import { describe, it, expect } from 'vitest'
import { render, screen, fireEvent } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { ReportsTable } from './ReportsTable'

const report = {
  id: 'doc-1',
  file_name: 'cbc.pdf',
  lab_name: 'Lab',
  report_date: '2026-04-27',
  extraction_status: 'complete' as const,
  explanation_text: null,
}

describe('ReportsTable keyboard use', () => {
  it('keeps you on the list when Enter is pressed on the row menu button', () => {
    render(
      <MemoryRouter initialEntries={['/reports']}>
        <Routes>
          <Route path="/reports" element={<ReportsTable reports={[report]} loading={false} />} />
          <Route path="/reports/:id" element={<p>detail page</p>} />
        </Routes>
      </MemoryRouter>,
    )
    const menuButton = screen.getByRole('button', { name: 'More actions' })
    fireEvent.keyDown(menuButton, { key: 'Enter' })
    expect(screen.queryByText('detail page')).toBeNull()

    fireEvent.click(menuButton)
    expect(screen.getByRole('menu')).toBeTruthy()
    fireEvent.keyDown(document, { key: 'Escape' })
    expect(screen.queryByRole('menu')).toBeNull()
  })
})

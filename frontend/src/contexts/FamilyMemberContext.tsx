/* eslint-disable react-refresh/only-export-components -- provider + its hook */
import { createContext, useContext, useState, useMemo } from 'react'
import { useFamilyMembers } from '../hooks/useFamilyMembers'
import type { FamilyMember } from '../lib/api'

interface FamilyMemberContextValue {
  activeMemberId: string | null
  activeMemberName: string
  setActiveMemberId: (id: string | null) => void
  members: FamilyMember[]
}

const FamilyMemberContext = createContext<FamilyMemberContextValue | null>(null)

export function FamilyMemberProvider({ children }: { children: React.ReactNode }) {
  const { members } = useFamilyMembers()
  const [selectedMemberId, setActiveMemberId] = useState<string | null>(null)

  // Safety: if the selected member is deleted (no longer in list), fall back to Self
  const isDeleted = members.length > 0 && !members.some((m) => m.id === selectedMemberId)
  const activeMemberId = isDeleted ? null : selectedMemberId

  const activeMemberName = useMemo(() => {
    if (!activeMemberId) return 'Self'
    const member = members.find((m) => m.id === activeMemberId)
    return member?.name ?? 'Self'
  }, [activeMemberId, members])

  const value = useMemo<FamilyMemberContextValue>(
    () => ({
      activeMemberId,
      activeMemberName,
      setActiveMemberId,
      members,
    }),
    [activeMemberId, activeMemberName, members],
  )

  return (
    <FamilyMemberContext.Provider value={value}>
      {children}
    </FamilyMemberContext.Provider>
  )
}

export function useFamilyMember(): FamilyMemberContextValue {
  const ctx = useContext(FamilyMemberContext)
  if (!ctx) {
    throw new Error('useFamilyMember must be used within FamilyMemberProvider')
  }
  return ctx
}

export interface Layer2FindingDefinition {
  canonical_name: string
  plain_explanation?: string
  reference_range?: string | null
}

export function parseLayer2Findings(raw: string | null): Layer2FindingDefinition[] {
  if (!raw) return []
  try {
    const parsed = JSON.parse(raw) as {
      findings?: Layer2FindingDefinition[]
      layer2?: { findings?: Layer2FindingDefinition[] }
    }
    return parsed.findings ?? parsed.layer2?.findings ?? []
  } catch {
    return []
  }
}

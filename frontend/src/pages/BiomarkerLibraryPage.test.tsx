import { describe, expect, it } from 'vitest'
import { parseLayer2Findings } from '../lib/layer2Findings'

describe('parseLayer2Findings', () => {
  it('reads findings from the Layer 2 root persisted in explanation_text', () => {
    const findings = parseLayer2Findings(JSON.stringify({
      findings: [
        {
          canonical_name: 'vitamin_b12_cyanocobalamin_eclia',
          plain_explanation: 'This test measures Vitamin B12, which is vital for nerve function and making red blood cells.',
          reference_range: '211.00 - 946.00 pg/mL',
        },
      ],
    }))

    expect(findings).toEqual([
      {
        canonical_name: 'vitamin_b12_cyanocobalamin_eclia',
        plain_explanation: 'This test measures Vitamin B12, which is vital for nerve function and making red blood cells.',
        reference_range: '211.00 - 946.00 pg/mL',
      },
    ])
  })

  it('keeps support for older wrapped layer2 findings', () => {
    const findings = parseLayer2Findings(JSON.stringify({
      layer2: {
        findings: [
          {
            canonical_name: 'hemoglobin',
            plain_explanation: 'Hemoglobin is the protein in your blood that carries oxygen.',
            reference_range: '12.00 - 15.00 g/dL',
          },
        ],
      },
    }))

    expect(findings).toEqual([
      {
        canonical_name: 'hemoglobin',
        plain_explanation: 'Hemoglobin is the protein in your blood that carries oxygen.',
        reference_range: '12.00 - 15.00 g/dL',
      },
    ])
  })
})

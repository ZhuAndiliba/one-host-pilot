export interface DiffLine {
  type: 'same' | 'add' | 'del'
  oldLine: number | null
  newLine: number | null
  text: string
}

export interface LineDiffResult {
  lines: DiffLine[]
  added: number
  removed: number
  hasChanges: boolean
}

function splitLines(text: string): string[] {
  if (text === '') return []
  return text.replace(/\r\n/g, '\n').split('\n')
}

/**
 * Compute a clean line-by-line diff (LCS-based) for systemd unit file previews.
 * Falls back to a compact prefix/suffix diff for very large inputs to keep UI instant.
 */
export function computeLineDiff(before: string, after: string): LineDiffResult {
  const a = splitLines(before)
  const b = splitLines(after)

  if (a.length === b.length && a.every((line, idx) => line === b[idx])) {
    return {
      lines: a.map((text, idx) => ({
        type: 'same',
        oldLine: idx + 1,
        newLine: idx + 1,
        text,
      })),
      added: 0,
      removed: 0,
      hasChanges: false,
    }
  }

  // Trim common prefix and suffix for fast LCS on middle section
  let start = 0
  while (start < a.length && start < b.length && a[start] === b[start]) {
    start += 1
  }

  let endA = a.length
  let endB = b.length
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) {
    endA -= 1
    endB -= 1
  }

  const lines: DiffLine[] = []
  for (let i = 0; i < start; i += 1) {
    lines.push({ type: 'same', oldLine: i + 1, newLine: i + 1, text: a[i]! })
  }

  const midA = a.slice(start, endA)
  const midB = b.slice(start, endB)
  const m = midA.length
  const n = midB.length

  let added = 0
  let removed = 0

  if (m * n <= 160_000) {
    // Classic LCS DP over middle slice
    const dp: number[][] = Array.from({ length: m + 1 }, () => new Array<number>(n + 1).fill(0))
    for (let i = m - 1; i >= 0; i -= 1) {
      const row = dp[i]!
      const nextRow = dp[i + 1]!
      for (let j = n - 1; j >= 0; j -= 1) {
        if (midA[i] === midB[j]) {
          row[j] = (nextRow[j + 1] ?? 0) + 1
        } else {
          row[j] = Math.max(nextRow[j] ?? 0, row[j + 1] ?? 0)
        }
      }
    }

    let i = 0
    let j = 0
    while (i < m && j < n) {
      if (midA[i] === midB[j]) {
        lines.push({
          type: 'same',
          oldLine: start + i + 1,
          newLine: start + j + 1,
          text: midA[i]!,
        })
        i += 1
        j += 1
      } else if ((dp[i + 1]![j] ?? 0) >= (dp[i]![j + 1] ?? 0)) {
        lines.push({
          type: 'del',
          oldLine: start + i + 1,
          newLine: null,
          text: midA[i]!,
        })
        removed += 1
        i += 1
      } else {
        lines.push({
          type: 'add',
          oldLine: null,
          newLine: start + j + 1,
          text: midB[j]!,
        })
        added += 1
        j += 1
      }
    }
    while (i < m) {
      lines.push({
        type: 'del',
        oldLine: start + i + 1,
        newLine: null,
        text: midA[i]!,
      })
      removed += 1
      i += 1
    }
    while (j < n) {
      lines.push({
        type: 'add',
        oldLine: null,
        newLine: start + j + 1,
        text: midB[j]!,
      })
      added += 1
      j += 1
    }
  } else {
    for (let i = 0; i < m; i += 1) {
      lines.push({ type: 'del', oldLine: start + i + 1, newLine: null, text: midA[i]! })
      removed += 1
    }
    for (let j = 0; j < n; j += 1) {
      lines.push({ type: 'add', oldLine: null, newLine: start + j + 1, text: midB[j]! })
      added += 1
    }
  }

  for (let i = endA, j = endB; i < a.length && j < b.length; i += 1, j += 1) {
    lines.push({ type: 'same', oldLine: i + 1, newLine: j + 1, text: a[i]! })
  }

  return {
    lines,
    added,
    removed,
    hasChanges: added > 0 || removed > 0,
  }
}

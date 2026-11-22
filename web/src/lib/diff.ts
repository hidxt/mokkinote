export interface DiffLine {
  type: "equal" | "added" | "removed";
  lineLeft?: number;
  lineRight?: number;
  text: string;
}

/**
 * Computes a clean line-level LCS diff between local (left) and server (right) text.
 */
export function computeLineDiff(leftText: string, rightText: string): DiffLine[] {
  const left = leftText.split("\n");
  const right = rightText.split("\n");
  const m = left.length;
  const n = right.length;

  // Guard very large inputs with simple prefix/suffix fallback
  if (m * n > 250_000) {
    const out: DiffLine[] = [];
    left.forEach((line, idx) => out.push({ type: "removed", lineLeft: idx + 1, text: line }));
    right.forEach((line, idx) => out.push({ type: "added", lineRight: idx + 1, text: line }));
    return out;
  }

  const dp: number[][] = Array.from({ length: m + 1 }, () => new Array<number>(n + 1).fill(0));
  for (let i = m - 1; i >= 0; i--) {
    for (let j = n - 1; j >= 0; j--) {
      if (left[i] === right[j]) {
        dp[i]![j] = dp[i + 1]![j + 1]! + 1;
      } else {
        dp[i]![j] = Math.max(dp[i + 1]![j]!, dp[i]![j + 1]!);
      }
    }
  }

  const result: DiffLine[] = [];
  let i = 0;
  let j = 0;
  while (i < m && j < n) {
    if (left[i] === right[j]) {
      result.push({ type: "equal", lineLeft: i + 1, lineRight: j + 1, text: left[i]! });
      i++;
      j++;
    } else if (dp[i + 1]![j]! >= dp[i]![j + 1]!) {
      result.push({ type: "removed", lineLeft: i + 1, text: left[i]! });
      i++;
    } else {
      result.push({ type: "added", lineRight: j + 1, text: right[j]! });
      j++;
    }
  }

  while (i < m) {
    result.push({ type: "removed", lineLeft: i + 1, text: left[i]! });
    i++;
  }
  while (j < n) {
    result.push({ type: "added", lineRight: j + 1, text: right[j]! });
    j++;
  }

  return result;
}

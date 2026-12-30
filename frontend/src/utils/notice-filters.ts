export function matchesSelectedValues(value: unknown, selected: unknown): boolean {
  if (!Array.isArray(selected)) {
    return false
  }
  return selected.map(String).includes(String(value))
}

const UNIT_GUID_PATTERN = /^([A-Za-z]+-\d+-)([0-9A-Za-z]+)$/
const VISIBLE_TAIL = 4

/**
 * Masked form of a combat-log character GUID for display, e.g.
 * `Player-1234-0A1B2C3D` → `Player-1234-…2C3D`. The realm prefix stays so
 * editors can tell characters apart; the per-character id is hidden so a
 * screenshot of the Review page does not leak it.
 */
export function maskCharacterGuid(guid: string): string {
  const match = UNIT_GUID_PATTERN.exec(guid)
  if (match) {
    const [, prefix, id] = match
    return id.length > VISIBLE_TAIL ? `${prefix}…${id.slice(-VISIBLE_TAIL)}` : `${prefix}…`
  }
  return guid.length > VISIBLE_TAIL ? `…${guid.slice(-VISIBLE_TAIL)}` : '…'
}

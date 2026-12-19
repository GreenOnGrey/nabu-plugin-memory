// The block «Commitments of subordinates» of the collection settings (FTR.NAB.MEM-0002 R3): only people with an
// email are offered — the collector matches participants by address — and the list stops at 20.
import type { Subordinate } from "../../api/types";

export const SUBORDINATE_LIMIT = 20;

/** The chosen people without the duplicates and without those without an email: the API rejects such a list, and
 * the chip of a person without an email says so (design §3.1). The change is forward only: the already collected
 * commitments of a removed person are not touched. */
export function cleanSubordinates(people: Subordinate[]): Subordinate[] {
  const seen = new Set<string>();
  const out: Subordinate[] = [];
  for (const p of people) {
    if (!p.id || seen.has(p.id) || !p.email.trim()) continue;
    seen.add(p.id);
    out.push({ ...p, email: p.email.trim() });
    if (out.length >= SUBORDINATE_LIMIT) break;
  }
  return out;
}

/** The chosen list with a person added: a duplicate or the 21st leaves the list as it was. */
export function addSubordinate(people: Subordinate[], person: Subordinate): Subordinate[] {
  if (!person.email.trim() || people.length >= SUBORDINATE_LIMIT) return people;
  if (people.some((p) => p.id === person.id)) return people;
  return [...people, person];
}

/** The label of a chosen person: the name when the memory has one, else the address. */
export function subordinateLabel(person: Subordinate): string {
  return person.name?.trim() || person.email || person.id;
}

import type { CommTag } from "../../api/types";

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** Whether the value of a URL filter is a tag id the API accepts. */
export function isTagId(value: string): boolean {
  return UUID.test(value);
}

/** Adds the person or topic chosen in the address to the loaded tag list when the list limit
 *  left it out (FTR.NAB.MEM-0001 R22, design §3.4): the filter chip and the graph still know
 *  the chosen tag. */
export function withSelectedTag(list: CommTag[], selected: CommTag | undefined): CommTag[] {
  if (!selected || list.some((tag) => tag.id === selected.id)) return list;
  return [...list, selected];
}

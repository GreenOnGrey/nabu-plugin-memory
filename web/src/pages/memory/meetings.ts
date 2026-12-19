// The rules of the recordings of meetings that the screen can check before the API
// (FTR.NAB.MEM-0003 R1, R5): the limits of a file, the moment of a proposal and the
// confirmed proposals of the note.
import type { MeetingCommitmentItem, MeetingProposal } from "../../api/types";

/** The limits of the form; the server checks the same before it takes the file. */
export const MEETING_MAX_BYTES = 500 * 1024 * 1024;
export const MEETING_MAX_SECONDS = 2 * 60 * 60;
/** The extensions the form offers: audio only, no video. */
export const MEETING_EXTENSIONS = [".mp3", ".m4a", ".wav", ".ogg", ".opus"] as const;

export type MeetingFileProblem = "format" | "size" | "duration" | null;

/** What is wrong with the chosen file, before it is sent: the extension and the type, the size, the duration
 * the browser knows. `null` — the file may be uploaded. */
export function meetingFileProblem(file: { name: string; type: string; size: number }, durationSeconds?: number | null): MeetingFileProblem {
  const name = file.name.toLowerCase();
  const byExtension = MEETING_EXTENSIONS.some((x) => name.endsWith(x));
  const byType = file.type.startsWith("audio/");
  if (!byExtension && !byType) return "format";
  if (file.size > MEETING_MAX_BYTES) return "size";
  if (durationSeconds != null && Number.isFinite(durationSeconds) && durationSeconds > MEETING_MAX_SECONDS) return "duration";
  return null;
}

/** The title of the form by default: the name of the file without its extension (R1). */
export function meetingTitle(fileName: string): string {
  const at = fileName.lastIndexOf(".");
  return (at > 0 ? fileName.slice(0, at) : fileName).trim();
}

/** A proposal as the note edits it: the person and the due date are optional. */
export interface ProposalDraft {
  index: number;
  text: string;
  owe: "mine" | "person";
  personId: string;
  /** the name of a person who is not in the memory yet: the API creates the person by name (R6) */
  personName: string;
  due: string;
  selected: boolean;
}

/** The draft of a proposal the model found. */
export function proposalDraft(p: MeetingProposal): ProposalDraft {
  return {
    index: p.index,
    text: p.text,
    owe: p.owe,
    personId: "",
    // a person known only by an address goes to the API as the address: the server recognises it and keeps it
    personName: p.personName?.trim() || p.personEmail?.trim() || "",
    due: p.due ?? "",
    selected: true,
  };
}

/** The body of POST /comm/meetings/{id}/commitments: the chosen proposals only, a person only when one is named
 * («должен человек»), the due date only when it is set. The direction «subordinate» is never sent — the server
 * derives it from the settings of the collection (R5). */
export function confirmPayload(drafts: ProposalDraft[]): { items: MeetingCommitmentItem[] } {
  const items: MeetingCommitmentItem[] = [];
  for (const d of drafts) {
    const text = d.text.trim();
    if (!d.selected || !text) continue;
    const item: MeetingCommitmentItem = { proposalIndex: d.index, text, owe: d.owe };
    if (d.owe === "person") {
      if (d.personId) item.personId = d.personId;
      else if (d.personName.trim()) item.personName = d.personName.trim();
    }
    if (d.due) item.due = d.due;
    items.push(item);
  }
  return { items };
}

/** «45:00» of a recording: the minutes and seconds of the player. */
export function durationText(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return "0:00";
  const s = Math.round(seconds);
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

/** The estimate of the queue: a meeting waits about one processing of the same length per place ahead (design §3.2). */
export function queueMinutes(position: number, processingSeconds?: number | null): number {
  const one = processingSeconds && processingSeconds > 0 ? Math.max(1, Math.round(processingSeconds / 60)) : 20;
  return Math.max(1, position) * one;
}

import { useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { api, ApiError } from "../../api/client";
import { keys } from "../../api/queries";
import type { CommTag, Commitment, Conversation } from "../../api/types";
import { errorText } from "../../lib/errors";
import { intlLocale } from "../../lib/i18n";
import { Empty, Icon, Modal, useToast } from "@green-on-grey/ui-kit";
import { TagChip, dueText } from "./tags";
import { TagPicker } from "./TagPicker";

type Bucket = "overdue" | "today" | "week" | "later" | "undated" | "closed";
const BUCKETS: Bucket[] = ["overdue", "today", "week", "later", "undated", "closed"];

/** The segments of the direction (FTR.NAB.MEM-0002 R5): the fourth one is what the chosen subordinates owe. */
export const COMMITMENT_DIRECTIONS = ["", "mine", "theirs", "subordinate"] as const;
export type CommitmentDirection = (typeof COMMITMENT_DIRECTIONS)[number];

/** The filter of the API of a direction, a state and one tag. */
export function commitmentsQuery(direction: CommitmentDirection, state: "open" | "closed", filter: Pick<CommTag, "id" | "kind"> | null): string {
  const query = new URLSearchParams({ state });
  if (direction) query.set("direction", direction);
  if (filter) query.set(filter.kind === "person" ? "person" : "topic", filter.id);
  return query.toString();
}

const day = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;

/** Groups of the list (design §3.6); called in a query function — it reads the clock. */
function bucketOf(c: Commitment, now: Date): Bucket {
  if (c.state !== "open") return "closed";
  if (!c.due) return "undated";
  const today = day(now);
  if (c.due < today) return "overdue";
  if (c.due === today) return "today";
  const sunday = new Date(now);
  sunday.setDate(now.getDate() + ((7 - now.getDay()) % 7));
  return c.due <= day(sunday) ? "week" : "later";
}

type Grouped = { c: Commitment; bucket: Bucket };

/** The commitments of a filter, each with its group of the list. */
export function useCommitments(query: string, enabled = true) {
  return useQuery({
    queryKey: keys.commitments(query),
    enabled,
    queryFn: async (): Promise<Grouped[]> => {
      const r = await api.get<{ items: Commitment[] }>(`/api/v1/commitments?${query}`);
      const now = new Date();
      return r.items.map((c) => ({ c, bucket: bucketOf(c, now) }));
    },
  });
}

/** The list by due day (design §3.6): a heading with the count over each
 * group that is not empty; the closed ones go without a heading. */
export function CommitmentGroups({ items, row }: { items: Grouped[]; row: (c: Commitment) => ReactNode }) {
  const { t } = useTranslation();
  return BUCKETS.map((b) => {
    const rows = items.filter((x) => x.bucket === b);
    if (rows.length === 0) return null;
    return (
      <section key={b}>
        {b !== "closed" && <div className={`cmgroup${b === "overdue" ? " late" : ""}`}>{t(`comm.cm.group.${b}`)} · {rows.length}</div>}
        {rows.map(({ c }) => row(c))}
      </section>
    );
  });
}

export function useCommitmentActions() {
  const qc = useQueryClient();
  const toast = useToast();
  const { t } = useTranslation();
  return useMutation({
    mutationFn: ({ id, ...body }: { id: string; state?: Commitment["state"]; due?: string | null }) => api.patch<Commitment>(`/api/v1/commitments/${id}`, body),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["commitments"] });
      qc.invalidateQueries({ queryKey: ["comm"] });
    },
    onError: (e) => toast({ kind: "error", title: errorText(t, e) }),
  });
}

/** One commitment (R11, R12): the checkbox closes and returns it; a closed
 * one says who closed it. */
export function CommitmentRow({ c, onTag, layout = "full", chatPath = (id) => `/chat/${id}` }: {
  c: Commitment; onTag?: (tag: CommTag) => void; layout?: "full" | "compact" | "narrow";
  /** the address of a conversation: the main one lives at "/" */
  chatPath?: (id: string) => string;
}) {
  // full: links and tags beside the text; compact: the text only; narrow: the tags under the text
  const compact = layout !== "full", tagsBelow = layout === "narrow";
  const { t, i18n } = useTranslation();
  const lng = intlLocale(i18n.language);
  const act = useCommitmentActions();
  const [editing, setEditing] = useState(false);
  const done = c.state !== "open";
  return (
    <div className={`cm${done ? " done" : ""}`}>
      <button type="button" className="cm-box" role="checkbox" aria-checked={done} aria-label={done ? t("comm.cm.reopen") : t("comm.cm.close")}
        disabled={act.isPending} onClick={() => act.mutate({ id: c.id, state: done ? "open" : "done" })}>
        {done && <Icon name="check" size={12} />}
      </button>
      <span className="cm-b">
        <span className="dir">{t(`comm.cm.${c.direction}`)}</span>
        <span className="what">{c.text}</span>
        {c.state === "cancelled" && <span className="auto">{t("comm.cm.cancelled")}</span>}
        {c.state === "done" && c.closedBy === "collector" && (
          <span className="auto">{t("comm.cm.auto")}
            {c.closeBasisUrl && <> · <a href={c.closeBasisUrl} target="_blank" rel="noreferrer">{t("comm.source")}</a></>}
          </span>
        )}
        {c.state === "done" && c.closedBy === "agent" && <span className="auto">{t("comm.cm.byAgent")}</span>}
        {c.origin === "chat" && (
          <span className="auto">{t("comm.cm.fromChat")}
            {!compact && c.conversationId && <> · <Link to={chatPath(c.conversationId)}>{t("comm.cm.openChat")}</Link></>}
          </span>
        )}
        {/* FTR.NAB.MEM-0003 R5: a commitment of a meeting names its moment in the recording */}
        {c.origin === "meeting" && (
          <span className="auto">{t("comm.cm.fromMeeting")}
            {c.basisUrl && <> · <Link to={c.basisUrl}>{t("comm.cm.moment")}</Link></>}
          </span>
        )}
        {tagsBelow && (c.person || c.topics.length > 0) && (
          <span className="tgs who">
            {c.person && <TagChip tag={c.person} onClick={onTag && (() => onTag(c.person!))} />}
            {c.topics.map((x) => <TagChip key={x.id} tag={x} onClick={onTag && (() => onTag(x))} />)}
          </span>
        )}
        {!compact && (
          <span className="links">
            {c.noteId && <Link to={`/plugins/memory?tab=comm&note=${c.noteId}`}>{c.noteTitle}</Link>}
            {c.basisUrl && c.origin !== "meeting" && <a href={c.basisUrl} target="_blank" rel="noreferrer">{t("comm.source")} <Icon name="ext" size={11} /></a>}
            {c.state === "open" && <button type="button" className="linkish" onClick={() => act.mutate({ id: c.id, state: "cancelled" })}>{t("comm.cm.cancel")}</button>}
          </span>
        )}
      </span>
      {!compact && (
        <span className="tgs">
          {c.person && <TagChip tag={c.person} onClick={onTag && (() => onTag(c.person!))} />}
          {c.topics.map((x) => <TagChip key={x.id} tag={x} onClick={onTag && (() => onTag(x))} />)}
        </span>
      )}
      {editing ? (
        <input type="date" className="inp due-inp" defaultValue={c.due ?? ""} autoFocus aria-label={t("comm.cm.due")}
          onBlur={(e) => { setEditing(false); if ((e.target.value || null) !== c.due) act.mutate({ id: c.id, due: e.target.value || null }); }}
          onKeyDown={(e) => { if (e.key === "Enter") (e.target as HTMLInputElement).blur(); if (e.key === "Escape") setEditing(false); }} />
      ) : (
        <button type="button" className={`when${c.overdue ? " late" : ""}`} onClick={() => setEditing(true)} title={t("comm.cm.changeDue")}>
          {c.due ? dueText(c.due, lng) : t("comm.cm.noDue")}
        </button>
      )}
    </div>
  );
}

/** The Commitments tab (design §3.6): by due day, with the direction and the
 * state as segments and one field of the person or the topic — the field of the
 * Communications tab (design §3.4): a choice of one kind replaces the other. */
export function CommitmentsTab({ onTag, subordinates }: { onTag: (tag: CommTag) => void; subordinates: boolean }) {
  const { t } = useTranslation();
  const [direction, setDirection] = useState<CommitmentDirection>("");
  const [state, setState] = useState<"open" | "closed">("open");
  // FTR.NAB.MEM-0002 R3: nothing is owed by the subordinates while the block is off, so its filter is not offered
  const directions = subordinates ? COMMITMENT_DIRECTIONS : COMMITMENT_DIRECTIONS.filter((d) => d !== "subordinate");
  // the picked filter keeps its own label: the list of the field is the last eight of the source, not the whole set
  const [filter, setFilter] = useState<Pick<CommTag, "id" | "kind" | "label"> | null>(null);
  const list = useCommitments(commitmentsQuery(direction, state, filter));
  const items = list.data ?? [];
  const convs = useQuery({ queryKey: keys.conversations(false), queryFn: () => api.get<{ items: Conversation[] }>("/api/v1/conversations?archived=false") });
  const qc = useQueryClient();
  const toast = useToast();
  type BulkState = { selection: Record<string, unknown>; count: number; busy: boolean; changed?: boolean; error?: unknown };
  const [bulk, setBulk] = useState<BulkState | null>(null);
  const mainId = convs.data?.items.find((x) => x.kind === "main")?.id;
  const chatPath = (id: string) => (id === mainId ? "/" : `/chat/${id}`);
  const selection = () => ({
    direction: direction || undefined,
    personId: filter?.kind === "person" ? filter.id : undefined,
    topicId: filter?.kind === "topic" ? filter.id : undefined,
  });
  const openBulk = async () => {
    const sel = selection();
    setBulk({ selection: sel, count: 0, busy: true });
    try {
      const r = await api.post<{ count: number }>("/api/v1/commitments/complete/preview", sel);
      setBulk({ selection: sel, count: r.count, busy: false });
    } catch (e) {
      setBulk({ selection: sel, count: 0, busy: false, error: e });
    }
  };
  const confirmBulk = async () => {
    if (!bulk) return;
    setBulk({ ...bulk, busy: true, error: undefined });
    try {
      const r = await api.post<{ completed: number }>("/api/v1/commitments/complete", { ...bulk.selection, expectedCount: bulk.count });
      setBulk(null);
      toast({ kind: "ok", title: t("comm.cm.completeDone", { count: r.completed }) });
      qc.invalidateQueries({ queryKey: ["commitments"] });
      qc.invalidateQueries({ queryKey: ["comm"] });
    } catch (e) {
      if (e instanceof ApiError && e.code === "selection_changed") {
        const current = Number(e.details.currentCount ?? 0);
        qc.invalidateQueries({ queryKey: ["commitments"] });
        if (Number.isFinite(current) && current === 0) {
          setBulk(null);
          toast({ kind: "info", title: t("comm.cm.completeGone") });
        } else {
          setBulk({ ...bulk, count: Number.isFinite(current) ? current : 0, busy: false, changed: true });
        }
      } else {
        setBulk({ ...bulk, busy: false, error: e });
      }
    }
  };
  const selectionText = [
    t(`comm.cm.filter.${direction || "all"}`),
    filter?.label,
  ].filter(Boolean).join(" · ") || t("comm.cm.completeAllSelection");
  return (
    <>
      <div className="ctlrow" style={{ marginBottom: 12 }}>
        <div className="mini-seg">
          {directions.map((d) => (
            <button key={d || "all"} className={direction === d ? "on" : ""} aria-pressed={direction === d} onClick={() => setDirection(d)}>{t(`comm.cm.filter.${d || "all"}`)}</button>
          ))}
        </div>
        <div className="mini-seg">
          {(["open", "closed"] as const).map((s) => (
            <button key={s} className={state === s ? "on" : ""} aria-pressed={state === s} onClick={() => setState(s)}>{t(`comm.cm.filter.${s}`)}</button>
          ))}
        </div>
        <TagPicker onPick={setFilter} />
        <span className="grow" />
        <button type="button" className="btn primary" style={{ height: 36, padding: "0 14px", boxSizing: "border-box" }}
          disabled={state !== "open" || items.length === 0 || list.isFetching} onClick={() => void openBulk()}
          title={state !== "open" ? t("comm.cm.completeClosed") : items.length === 0 ? t("comm.cm.completeEmpty") : undefined}>
          {t("comm.cm.completeAll")}
        </button>
      </div>
      {filter && (
        <div className="tgs cm-filter">
          <TagChip tag={filter} removeLabel={t("comm.removeFilter")} onRemove={() => setFilter(null)} />
          {list.data && <span className="small muted">{t("chat.commitments.count", { count: items.length })}</span>}
        </div>
      )}
      {list.error && <div className="err-text">{errorText(t, list.error)}</div>}
      {list.data && items.length === 0 && <Empty icon="check" title={t(direction === "subordinate" && state === "open" ? "comm.cm.emptySubordinate" : state === "open" ? "comm.cm.empty" : "comm.cm.emptyClosed")} />}
      <CommitmentGroups items={items} row={(c) => <CommitmentRow key={c.id} c={c} onTag={onTag} chatPath={chatPath} />} />
      {bulk && (
        <Modal title={t("comm.cm.completeTitle")} onClose={() => { if (!bulk.busy) setBulk(null); }} footer={<>
          <button className="btn ghost" disabled={bulk.busy} onClick={() => setBulk(null)}>{t("common.cancel")}</button>
          {bulk.error
            ? <button className="btn primary" disabled={bulk.busy} onClick={() => void openBulk()}>{t("comm.cm.completeRetry")}</button>
            : <button className="btn primary" disabled={bulk.busy || bulk.count === 0} onClick={() => void confirmBulk()}>
                {bulk.busy ? t("comm.cm.completeWorking") : t("comm.cm.completeConfirm", { count: bulk.count })}
              </button>}
        </>}>
          {bulk.busy && bulk.count === 0 && !bulk.error
            ? <p style={{ marginTop: 0 }}>{t("comm.cm.completeChecking")}</p>
            : bulk.error
              ? <div className="err-text">{errorText(t, bulk.error)}</div>
              : (
                <>
                  <p style={{ marginTop: 0 }}>{t("comm.cm.completeText", { count: bulk.count })}</p>
                  <div className="small muted">{t("comm.cm.completeSelection", { selection: selectionText })}</div>
                  <div className="small muted" style={{ marginTop: 8 }}>{t("comm.cm.completeHint")}</div>
                  {bulk.changed && <div className="nbar amber" style={{ marginTop: 10 }}><Icon name="alert" /><span>{t("comm.cm.completeChanged")}</span></div>}
                </>
              )}
        </Modal>
      )}
    </>
  );
}

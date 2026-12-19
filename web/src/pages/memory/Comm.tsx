import { useEffect, useMemo, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { api, qs, request } from "../../api/client";
import { apiUrl } from "../../api/base";
import { keys } from "../../api/queries";
import type { CommGraph, CommNote, CommState, CommTag, List, Meeting } from "../../api/types";
import { errorText } from "../../lib/errors";
import { intlLocale } from "../../lib/i18n";
import { Combobox, Empty, Graph, Icon, Modal, useToast, type ComboItem, type GraphEdge, type GraphNode, type GraphSelection } from "@green-on-grey/ui-kit";
import { CommitmentRow } from "./Commitments";
import { LevelChip, MoreChips, TagChip, notePeriod, noteWhen, sourceIcon, sourceName, sourceTitle } from "./tags";
import { TagPicker } from "./TagPicker";
import { MEETING_MAX_BYTES, MEETING_MAX_SECONDS, confirmPayload, durationText, meetingFileProblem, meetingTitle, proposalDraft, queueMinutes, type ProposalDraft } from "./meetings";

export interface CommFilter {
  q: string;
  person: string;
  topic: string;
  source: string;
  period: "7" | "30" | "90" | "all";
}

const PERIODS = ["7", "30", "90", "all"] as const;

/** The parameters of a query; called in query functions — the period reads the clock. */
function params(f: CommFilter, extra?: Record<string, string>): string {
  const p = new URLSearchParams(extra);
  if (f.q) p.set("q", f.q);
  if (f.person && !p.has("person")) p.set("person", f.person);
  if (f.topic && !p.has("topic")) p.set("topic", f.topic);
  if (f.source) p.set("source", f.source);
  if (f.period !== "all") p.set("from", new Date(Date.now() - Number(f.period) * 86_400_000).toISOString());
  return p.toString();
}

/** How many chips a cell of the table shows (FTR.NAB.CMN-0003 design §3.3, decision 28): a note with a dozen people
 *  made the row as tall as the screen; the rest is «+N», and the note holds them all. */
const CHIPS = 3;

/** The Communications tab (R18, R19, design §3.3–3.5): the table and the
 * graph are two views of one filtered set; a note opens in a window of the whole page. */
export function CommTab({ state, filter, setFilter, view, setView, noteId, setNote, people, topics, audioAt }: {
  state: CommState; filter: CommFilter; setFilter: (patch: Partial<CommFilter>) => void;
  view: "table" | "graph"; setView: (v: "table" | "graph") => void;
  noteId: string | null; setNote: (id: string | null) => void; people: CommTag[]; topics: CommTag[];
  /** the second of the recording a link to a moment names (FTR.NAB.MEM-0003 R7) */
  audioAt?: number;
}) {
  const { t, i18n } = useTranslation();
  const lng = intlLocale(i18n.language);
  const [uploading, setUploading] = useState(false);
  const [pick, setPicked] = useState<GraphSelection>(null);
  const [minLinks, setMinLinks] = useState(0);
  /** a request to centre a node: a new object each time, so choosing the same node again centres it (R21) */
  const [centered, setCentered] = useState<{ id: string } | undefined>(undefined);
  const key = JSON.stringify(filter);
  const notes = useQuery({
    queryKey: keys.commNotes(key), enabled: view === "table",
    queryFn: () => api.get<List<CommNote>>(`/api/v1/comm/notes?limit=100&${params(filter)}`),
  });
  const graph = useQuery({
    queryKey: keys.commGraph(`${key}:${minLinks}`), enabled: view === "graph",
    queryFn: () => api.get<CommGraph>(`/api/v1/comm/graph?minLinks=${minLinks}&${params(filter)}`),
  });
  // a selection the new answer no longer holds (another filter or minLinks) is dropped
  const picked = pick && graph.data && (pick.kind === "node" ? [pick.id] : [pick.source, pick.target]).every((id) => graph.data.nodes.some((n) => n.id === id)) ? pick : null;
  const pickTag = (tag: CommTag) => setFilter(tag.kind === "person" ? { person: tag.id } : { topic: tag.id });
  const active = [
    filter.person && people.find((p) => p.id === filter.person),
    filter.topic && topics.find((p) => p.id === filter.topic),
  ].filter(Boolean) as CommTag[];
  const filtered = Boolean(filter.q || filter.person || filter.topic || filter.source);
  const reset = () => setFilter({ q: "", person: "", topic: "", source: "" });
  // the person or the topic of the filter is the node of the graph: it is highlighted and centred (R21, design §3.3),
  // and one the graph does not show gets the hint by the slider
  const chosen = active[0];
  const shownChosen = chosen && graph.data?.nodes.some((n) => n.id === chosen.id) ? chosen : null;
  useEffect(() => {
    if (view === "graph" && shownChosen) setCentered({ id: shownChosen.id });
  }, [view, shownChosen?.id]);

  return (
    <>
      <CollectBanner state={state} />
      <div className="ctlrow" style={{ marginBottom: 12 }}>
        <div className="search">
          <Icon name="search" />
          <input value={filter.q} onChange={(e) => setFilter({ q: e.target.value })} placeholder={t("comm.search")} aria-label={t("comm.search")} />
        </div>
        <TagPicker onPick={(tag) => setFilter(tag.kind === "person" ? { person: tag.id, topic: "" } : { topic: tag.id, person: "" })} />
        {state.sources.length > 1 && (
          <select className="sel" value={filter.source} onChange={(e) => setFilter({ source: e.target.value })} aria-label={t("comm.sourceFilter")}>
            <option value="">{t("comm.sourceFilter")}</option>
            {state.sources.map((s) => <option key={s.itemId + s.source} value={s.source}>{sourceTitle(t, s)}</option>)}
          </select>
        )}
        <select className="sel" value={filter.period} onChange={(e) => setFilter({ period: e.target.value as CommFilter["period"] })} aria-label={t("comm.period.label")}>
          {PERIODS.map((p) => <option key={p} value={p}>{p === "all" ? t("comm.period.all") : t("comm.period.days", { count: Number(p) })}</option>)}
        </select>
        {/* FTR.NAB.MEM-0003 R1, design §3.1: a recording is uploaded here, while the memory itself may be switched off */}
        {state.meetings?.enabled && (
          <button className="btn primary" onClick={() => setUploading(true)}><Icon name="mic" size={15} />{t("comm.meetings.upload")}</button>
        )}
        <div className="mini-seg view-seg" role="group" aria-label={t("comm.view.label")}>
          <button className={view === "table" ? "on" : ""} aria-pressed={view === "table"} onClick={() => setView("table")}><Icon name="table" size={15} /><span>{t("comm.view.table")}</span></button>
          <button className={view === "graph" ? "on" : ""} aria-pressed={view === "graph"} onClick={() => setView("graph")}><Icon name="graph" size={15} /><span>{t("comm.view.graph")}</span></button>
        </div>
      </div>
      <div className="tgs" style={{ marginBottom: 12, alignItems: "center" }}>
        {active.map((tag) => (
          <TagChip key={tag.id} tag={tag} removeLabel={t("comm.removeFilter")} onRemove={() => setFilter(tag.kind === "person" ? { person: "" } : { topic: "" })} />
        ))}
        {view === "table" && notes.data && <span className="small muted">{t("comm.count", { count: notes.data.items.length })}{notes.data.nextCursor ? "+" : ""}</span>}
        {view === "graph" && graph.data && <span className="small muted">{t("comm.graph.shown", { nodes: graph.data.nodes.length, totalNodes: graph.data.totalNodes, edges: graph.data.edges.length, totalEdges: graph.data.totalEdges })}</span>}
      </div>

      {view === "table" && <MeetingQueue />}

      {view === "table" && (
        <>
            {notes.error && <div className="err-text">{errorText(t, notes.error)} <button className="btn sm" onClick={() => notes.refetch()}>{t("comm.retry")}</button></div>}
            {notes.isLoading && <div className="skeleton-rows" aria-hidden="true"><i /><i /><i /><i /></div>}
            {notes.data?.items.length === 0 && (
              <Empty icon="brain" title={filtered ? t("comm.notFound") : t("comm.empty")}>
                {filtered ? <div style={{ marginTop: 10 }}><button className="btn sm" onClick={reset}>{t("comm.resetFilters")}</button></div> : t("comm.emptyHint")}
              </Empty>
            )}
            {(notes.data?.items.length ?? 0) > 0 && (
              <table className="t comm-t">
                <thead><tr>
                  <th>{t("comm.cols.when")}</th><th>{t("comm.cols.source")}</th><th>{t("comm.cols.volume")}</th><th>{t("comm.people")}</th><th>{t("comm.topics")}</th>
                  <th>{t("comm.cols.summary")}</th><th title={t("comm.cols.openTitle")}>{t("comm.cols.open")}</th>
                </tr></thead>
                <tbody>
                  {notes.data!.items.map((n) => (
                    <tr key={n.id} className={noteId === n.id ? "sel-row" : ""} onClick={() => setNote(n.id)}>
                      <td className="small nowrap" data-l={t("comm.cols.when")}><LevelChip level={n.level} />{notePeriod(n, lng)}</td>
                      <td className="small nowrap" data-l={t("comm.cols.source")}><Icon name={sourceIcon(n.source)} size={14} /> {sourceName(t, n.source)}</td>
                      <td className="small nowrap" data-l={t("comm.cols.volume")}>
                        {/* FTR.NAB.MEM-0001 R17: a meeting has a duration instead of the number of messages */}
                        {n.level === "meeting"
                          ? durationText(Math.max(0, (Date.parse(n.lastAt) - Date.parse(n.firstAt)) / 1000))
                          : <>{t("comm.days", { count: n.days })} · {t("comm.note.messages", { count: n.messageCount })}</>}
                      </td>
                      <td><div className="tgs">{n.people.slice(0, CHIPS).map((p) => <TagChip key={p.id} tag={p} onClick={() => pickTag(p)} />)}
                        <MoreChips tags={n.people.slice(CHIPS)} kind="person" /></div></td>
                      <td><div className="tgs">{n.topics.slice(0, CHIPS).map((p) => <TagChip key={p.id} tag={p} onClick={() => pickTag(p)} />)}
                        <MoreChips tags={n.topics.slice(CHIPS)} kind="topic" /></div></td>
                      <td><button type="button" className="note-open" onClick={() => setNote(n.id)}><b>{n.title}</b></button><div className="ex">{n.excerpt}</div></td>
                      <td>{n.openCommitments > 0 && <span className="due" title={t("comm.cols.openTitle")}>{n.openCommitments}</span>}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
        </>
      )}

      {view === "table" && noteId && (
        <NotePanel id={noteId} audioAt={audioAt} onClose={() => setNote(null)} onTag={pickTag}
          nav={{ ids: notes.data?.items.map((n) => n.id) ?? [], onOpen: setNote }} />
      )}

      {view === "graph" && (
        <div className={picked ? "split" : undefined}>
          <div>
            {graph.error && <div className="err-text">{errorText(t, graph.error)}</div>}
            {graph.isLoading && <div className="gwrap loading">{t("common.loading")}</div>}
            {graph.data && graph.data.nodes.length < 2 && (
              <Empty icon="graph" title={t("comm.graph.few")}><div style={{ marginTop: 10 }}><button className="btn sm" onClick={() => setView("table")}>{t("comm.view.table")}</button></div></Empty>
            )}
            {graph.data && graph.data.nodes.length >= 2 && (
              <PeopleGraph graph={graph.data} picked={picked} onPick={setPicked} center={centered} focus={shownChosen?.id}
                onOpen={(id) => { setCentered({ id }); setPicked({ kind: "node", id }); }} />
            )}
            {chosen && !shownChosen && <div className="small muted" style={{ marginBottom: 6 }}>{t("comm.graph.notShown")} — {chosen.label}</div>}
            <label className="gctl">
              {t("comm.graph.minLinks", { count: minLinks })}
              <input type="range" min={0} max={10} value={minLinks} onChange={(e) => setMinLinks(Number(e.target.value))} />
            </label>
          </div>
          {picked && graph.data && (
            <PickedPanel picked={picked} graph={graph.data} filter={filter} onClose={() => setPicked(null)}
              onNote={(id) => { setView("table"); setNote(id); }}
              onAll={(tags) => { setFilter(Object.assign({}, ...tags.map((x) => (x.kind === "person" ? { person: x.id } : { topic: x.id })))); setView("table"); }} />
          )}
        </div>
      )}

      {uploading && <MeetingUpload onClose={() => setUploading(false)} onDone={() => setUploading(false)} />}
    </>
  );
}

/** The recordings that are waiting or being processed (FTR.NAB.MEM-0003 R2, design §3.2): a bar above the table,
 * the place in the queue and an estimate, cancel for a waiting or a running one, retry for a failed one. */
function MeetingQueue() {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const toast = useToast();
  const list = useQuery({
    queryKey: ["comm", "meetings", "active"],
    queryFn: () => api.get<{ items: Meeting[] }>("/api/v1/comm/meetings?status=active"),
    // a running meeting changes its status by itself; a bar of failures waits for the user
    refetchInterval: (q) => (q.state.data?.items.some((m) => m.status !== "failed") ? 5000 : false),
  });
  const act = useMutation({
    mutationFn: ({ id, action }: { id: string; action: "cancel" | "retry" }) => api.post(`/api/v1/comm/meetings/${id}/${action}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["comm"] }),
    onError: (e) => toast({ kind: "error", title: errorText(t, e) }),
  });
  const items = list.data?.items ?? [];
  if (items.length === 0) return null;
  const running = items.find((m) => m.status === "transcribing" || m.status === "summarizing");
  const total = items.length;
  return (
    <div className="meeting-queue">
      <div className="small muted">{t("comm.meetings.queue.summary", { count: total })}</div>
      {items.map((m) => {
        const failed = m.status === "failed";
        const eta = !failed && m.status === "queued" ? queueMinutes(m.position, running?.durationSeconds) : 0;
        return (
          <div className={`nbar ${failed ? "amber" : "info"}`} key={m.id} role="status">
            <Icon name={failed ? "alert" : "mic"} />
            <span className="grow">
              <b>{m.title}</b> — {t(`comm.meetings.status.${m.status}`)}
              {m.status === "queued" && m.position > 0 && <> · {t("comm.meetings.queue.position", { position: m.position, total })}</>}
              {eta > 0 && <> · {t("comm.meetings.queue.eta", { minutes: eta })}</>}
              {failed && m.errorClass && <> · {t(`comm.meetings.error.${m.errorClass}`, { defaultValue: t("comm.meetings.status.failed") })}</>}
            </span>
            {failed
              ? <button className="btn sm" disabled={act.isPending} onClick={() => act.mutate({ id: m.id, action: "retry" })}>{t("comm.meetings.retry")}</button>
              : <button className="btn ghost sm" disabled={act.isPending} onClick={() => act.mutate({ id: m.id, action: "cancel" })}>{t("common.cancel")}</button>}
          </div>
        );
      })}
    </div>
  );
}

/** The form of a recording (FTR.NAB.MEM-0003 R1, design §3.1): the file, its title, the date and the language;
 * the limits of the server are checked here first, the share of the body is shown while it goes. */
function MeetingUpload({ onClose, onDone }: { onClose: () => void; onDone: () => void }) {
  const { t, i18n } = useTranslation();
  const qc = useQueryClient();
  const toast = useToast();
  const [file, setFile] = useState<File | null>(null);
  const [title, setTitle] = useState("");
  const [at, setAt] = useState(() => localDateTime(new Date()));
  const [language, setLanguage] = useState(i18n.language === "ru" || i18n.language === "en" ? i18n.language : "auto");
  const [duration, setDuration] = useState<number | null>(null);
  const [progress, setProgress] = useState(0);
  const problem = file ? meetingFileProblem(file, duration) : null;
  // FTR.NAB.MEM-0003 design §3.1: «Отмена» stops the body and leaves nothing in the queue; a meeting the
  // server has already taken is cancelled at once
  const sending = useRef<AbortController | null>(null);
  const cancelled = useRef(false);
  const taken = useRef<Meeting | null>(null);
  const abortMeeting = (id: string) => api.post(`/api/v1/comm/meetings/${id}/cancel`)
    .then(() => qc.invalidateQueries({ queryKey: ["comm"] }))
    .catch(() => undefined);
  const upload = useMutation({
    mutationFn: (form: FormData) => api.upload<{ meeting: Meeting }>("/api/v1/comm/meetings", form, setProgress, sending.current?.signal),
    onSuccess: (r) => {
      taken.current = r.meeting;
      if (cancelled.current) {
        void abortMeeting(r.meeting.id);
        return;
      }
      qc.invalidateQueries({ queryKey: ["comm"] });
      toast({ kind: "ok", title: t("comm.meetings.queued") });
      onDone();
    },
    onError: (e) => {
      if (cancelled.current) return; // the user dropped it: no toast and no queue entry
      toast({ kind: "error", title: errorText(t, e) });
    },
  });
  const pick = (f: File | undefined) => {
    setDuration(null);
    setProgress(0);
    upload.reset();
    if (!f) { setFile(null); return; }
    setFile(f);
    setTitle(meetingTitle(f.name));
    // the duration is known before the upload only from the file itself; a format without metadata is checked by the server
    if (typeof Audio === "undefined") return;
    const url = URL.createObjectURL(f);
    const probe = new Audio();
    probe.preload = "metadata";
    probe.addEventListener("loadedmetadata", () => { setDuration(Number.isFinite(probe.duration) ? probe.duration : null); URL.revokeObjectURL(url); }, { once: true });
    probe.addEventListener("error", () => URL.revokeObjectURL(url), { once: true });
    probe.src = url;
  };
  const cancel = () => {
    cancelled.current = true;
    sending.current?.abort();
    sending.current = null;
    const id = taken.current?.id;
    taken.current = null;
    onClose();
    if (id) void abortMeeting(id);
  };
  const submit = () => {
    if (!file || problem) return;
    cancelled.current = false;
    sending.current = new AbortController();
    const form = new FormData();
    form.append("file", file);
    if (title.trim()) form.append("title", title.trim());
    if (at) form.append("meetingAt", new Date(at).toISOString());
    form.append("language", language);
    upload.mutate(form);
  };
  const fail = upload.error ? errorText(t, upload.error) : problem ? t(`comm.meetings.fileProblem.${problem}`, { maxMb: MEETING_MAX_BYTES >> 20, maxHours: MEETING_MAX_SECONDS / 3600 }) : "";
  return (
    <Modal title={t("comm.meetings.uploadTitle")} onClose={cancel} footer={<>
      <button className="btn ghost" onClick={cancel}>{t("common.cancel")}</button>
      <button className="btn primary" disabled={!file || Boolean(problem) || upload.isPending} onClick={submit}>{t("comm.meetings.uploadAction")}</button>
    </>}>
      <label className={`meeting-drop${file ? " has-file" : ""}`} onDragOver={(e) => e.preventDefault()}
        onDrop={(e) => { e.preventDefault(); pick(e.dataTransfer.files?.[0]); }}>
        <input type="file" accept={`audio/*,${[".mp3", ".m4a", ".wav", ".ogg", ".opus"].join(",")}`} className="sr-only" aria-label={t("comm.meetings.chooseFile")}
          onChange={(e) => pick(e.target.files?.[0])} />
        <Icon name="upload" />
        <span className="grow">{file ? file.name : t("comm.meetings.chooseFile")}</span>
        {file && <span className="small muted">{fileSize(file.size, intlLocale(i18n.language))}{duration != null ? ` · ${durationText(duration)}` : ""}</span>}
      </label>
      <p className="small muted meeting-limit">{t("comm.meetings.limits", { maxMb: MEETING_MAX_BYTES >> 20, maxHours: MEETING_MAX_SECONDS / 3600 })}</p>
      <label className="field">{t("comm.meetings.field.title")}
        <input className="inp" value={title} maxLength={200} onChange={(e) => setTitle(e.target.value)} />
      </label>
      <div className="row meeting-when" style={{ gap: 10 }}>
        <label className="field grow meeting-when-field meeting-when-date">{t("comm.meetings.field.time")}
          <input className="inp meeting-when-input" type="datetime-local" value={at} onChange={(e) => setAt(e.target.value)} />
        </label>
        <label className="field meeting-when-field meeting-when-lang">{t("comm.meetings.field.language")}
          <select className="sel meeting-when-select" value={language} onChange={(e) => setLanguage(e.target.value)}>
            {(["ru", "en", "auto"] as const).map((l) => <option key={l} value={l}>{t(`comm.meetings.language.${l}`)}</option>)}
          </select>
        </label>
      </div>
      <p className="small muted">{t("comm.meetings.hint")}</p>
      {upload.isPending && <div className="meeting-bar" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(progress * 100)}><i style={{ width: `${Math.round(progress * 100)}%` }} /></div>}
      {fail && <div className="small err-t">{fail}</div>}
    </Modal>
  );
}

const pad2 = (n: number) => String(n).padStart(2, "0");

/** The local date and time of a `datetime-local` field. */
function localDateTime(d: Date): string {
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}T${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
}

function fileSize(bytes: number, lng: string): string {
  const unit = bytes >= 1024 * 1024 ? "megabyte" : "kilobyte";
  return new Intl.NumberFormat(lng, { style: "unit", unit, maximumFractionDigits: 1 }).format(bytes / (unit === "megabyte" ? 1024 * 1024 : 1024));
}

/** What the collection is doing, above the data (design §3.7). */function CollectBanner({ state }: { state: CommState }) {
  const { t } = useTranslation();
  const c = state.collect;
  if (c.backfill) {
    const pct = c.backfill.total ? Math.round((c.backfill.done / c.backfill.total) * 100) : 0;
    return (
      <div className="nbar info" role="status"><Icon name="repeat" />
        <span className="grow">{t("comm.banner.backfill", { done: c.backfill.done, total: c.backfill.total })}</span>
        <div className="meter"><i style={{ width: `${pct}%` }} /></div>
      </div>
    );
  }
  if (c.status === "paused" && c.pauseKind === "source_access") {
    return <div className="nbar amber" role="status"><Icon name="alert" /><span className="grow"><b>{t("comm.banner.paused")}</b> {t("comm.banner.access")}</span><Link className="btn sm" to="/connections">{t("nav.connections")}</Link></div>;
  }
  if (c.status === "paused" && c.pauseKind === "budget") {
    return <div className="nbar amber" role="status"><Icon name="alert" /><span className="grow"><b>{t("comm.banner.paused")}</b> {t("comm.banner.budget")}</span></div>;
  }
  if (c.status === "paused") {
    return <div className="nbar amber" role="status"><Icon name="pause" /><span className="grow"><b>{t("comm.banner.paused")}</b> {t("comm.banner.byUser")}</span></div>;
  }
  if (c.status === "off" && state.counts.notes > 0) {
    return <div className="nbar amber" role="status"><Icon name="alert" /><span className="grow">{t("comm.banner.off", { days: state.retentionDays })}</span></div>;
  }
  return null;
}

/** The graph of people and topics (R19, design §3.5) on the graph of the kit: a node per
 * tag sized by its days of communication, an edge per pair that meets in a record; a node is dragged, and the
 * button of the kit puts the moved nodes back (FTR.NAB.MEM-0001 R21). */
function PeopleGraph({ graph, picked, onPick, center, focus, onOpen }: {
  graph: CommGraph; picked: GraphSelection; onPick: (p: GraphSelection) => void;
  center?: { id: string }; focus?: string; onOpen?: (id: string) => void;
}) {
  const { t } = useTranslation();
  const days = useMemo(() => new Map(graph.nodes.map((n) => [n.id, n.days])), [graph]);
  const nodes = useMemo<GraphNode[]>(() => graph.nodes.map((n) => ({ id: n.id, label: n.label, group: n.kind === "person" ? 1 : 2, size: n.days || n.notes, hideLabel: n.days < 5 })), [graph]);
  const edges = useMemo<GraphEdge[]>(() => graph.edges.map((e) => ({ source: e.a, target: e.b, weight: e.days || e.notes })), [graph]);
  return <Graph nodes={nodes} edges={edges} ariaLabel={t("comm.graph.aria")} selected={picked} onSelect={onPick}
    legend={[{ group: 1, label: t("comm.people") }, { group: 2, label: t("comm.topics") }]}
    draggable center={center} focus={focus} onOpen={onOpen}
    nodeLabel={(n) => t("comm.graph.nodeDays", { label: n.label, count: days.get(n.id) ?? n.size })} />;
}

/** The notes of a node or of an edge of the graph (design §3.5). */
function PickedPanel({ picked, graph, filter, onClose, onNote, onAll }: {
  picked: NonNullable<GraphSelection>; graph: CommGraph; filter: CommFilter; onClose: () => void;
  onNote: (id: string) => void; onAll: (tags: CommTag[]) => void;
}) {
  const { t, i18n } = useTranslation();
  const lng = intlLocale(i18n.language);
  const ids = picked.kind === "node" ? [picked.id] : [picked.source, picked.target];
  const tags = ids.map((id) => graph.nodes.find((n) => n.id === id)).filter(Boolean) as CommGraph["nodes"];
  const extra: Record<string, string> = {};
  for (const n of tags) extra[n.kind] = n.id;
  const twoOfAKind = tags.length === 2 && tags[0].kind === tags[1].kind;
  const notes = useQuery({
    queryKey: keys.commNotes(JSON.stringify({ filter, ids })),
    queryFn: async () => {
      const r = await api.get<List<CommNote>>(`/api/v1/comm/notes?limit=100&${params(filter, extra)}`);
      // two people or two topics: the API filters by one of each kind, the other is matched here
      if (!twoOfAKind) return r.items;
      const other = tags[0].id;
      return r.items.filter((n) => [...n.people, ...n.topics].some((x) => x.id === other));
    },
  });
  const linked = picked.kind === "node"
    ? graph.edges.filter((e) => e.a === picked.id || e.b === picked.id).map((e) => graph.nodes.find((n) => n.id === (e.a === picked.id ? e.b : e.a))!).filter(Boolean)
    : [];
  return (
    <aside className="panel gpanel" aria-label={t("comm.graph.panel")}>
      <div className="panel-h">
        <div className="tgs grow">{tags.map((n) => <TagChip key={n.id} tag={n} />)}</div>
        <button className="iconbtn" onClick={onClose} aria-label={t("common.close")}><Icon name="x" size={16} /></button>
      </div>
      {linked.length > 0 && <><div className="lab">{t("comm.graph.linked")}</div><div className="tgs">{linked.map((n) => <TagChip key={n.id} tag={n} />)}</div></>}
      <div className="lab">{t("comm.notes")}{notes.data ? ` · ${notes.data.length}` : ""}</div>
      {notes.data?.slice(0, 8).map((n) => (
        <div className="nb-mrow-wrap" key={n.id}>
          <button type="button" className="mrow grow" onClick={() => onNote(n.id)}>
            <span className="small muted"><LevelChip level={n.level} />{notePeriod(n, lng)} · {sourceName(t, n.source)}</span>
            <b>{n.title}</b>
            <span className="small t2">{n.excerpt}</span>
          </button>
          {n.sourceUrl && <a className="iconbtn nb-ext" href={n.sourceUrl} target="_blank" rel="noreferrer"
            aria-label={t("comm.note.openSource")} title={t("comm.note.openSource")}><Icon name="ext" size={14} /></a>}
        </div>
      ))}
      {!twoOfAKind && (notes.data?.length ?? 0) > 0 && <button type="button" className="linkish" style={{ marginTop: 10 }} onClick={() => onAll(tags)}>{t("comm.graph.showAll", { count: notes.data!.length })}</button>}
    </aside>
  );
}

/** The messages a record shows first (design §3.2): the key ones of a compacted record, up to 20; a record the
 * compaction did not touch shows its first three. */
function keyMessages(n: CommNote) {
  const key = (n.messages ?? []).filter((m) => m.key);
  return key.length ? key.slice(0, 20) : (n.messages ?? []).slice(0, 3);
}

/** A note in a window of nearly the whole page (FTR.NAB.CMN-0003 design §3.4, decisions 3 and 29): the summary, people
 * and topics, commitments and the links to the source messages; editing and deleting; the arrows walk the filtered
 * list without losing the filter or the place in the table. */
function NotePanel({ id, audioAt, onClose, onTag, nav }: {
  id: string; audioAt?: number; onClose: () => void; onTag: (tag: CommTag) => void;
  /** the notes of the table in the order it shows them: «‹» and «›» open the neighbours */
  nav?: { ids: string[]; onOpen: (id: string) => void };
}) {
  const { t, i18n } = useTranslation();
  const lng = intlLocale(i18n.language);
  const qc = useQueryClient();
  const toast = useToast();
  const note = useQuery({ queryKey: keys.commNote(id), queryFn: () => api.get<CommNote>(`/api/v1/comm/notes/${id}`), retry: false });
  const [edit, setEdit] = useState<{ title: string; summary: string } | null>(null);
  const [topic, setTopic] = useState("");
  const [deleting, setDeleting] = useState(false);
  const [allSources, setAllSources] = useState(false);
  const inv = () => qc.invalidateQueries({ queryKey: ["comm"] });
  const fail = (e: unknown) => toast({ kind: "error", title: errorText(t, e) });
  const patch = useMutation({ mutationFn: (body: Record<string, unknown>) => api.patch<CommNote>(`/api/v1/comm/notes/${id}`, body), onSuccess: () => { inv(); setEdit(null); setTopic(""); }, onError: fail });
  const del = useMutation({ mutationFn: () => api.del(`/api/v1/comm/notes/${id}`), onSuccess: () => { inv(); onClose(); }, onError: fail });
  const n = note.data;
  // FTR.NAB.MEM-0003 R4, R7: a meeting keeps its recording and proposals beside the note
  const meetingId = n?.level === "meeting" ? n.itemId : "";
  const meeting = useQuery({
    queryKey: ["comm", "meeting", meetingId], enabled: Boolean(meetingId), retry: false,
    queryFn: () => api.get<Meeting>(`/api/v1/comm/meetings/${meetingId}`),
  });
  const audio = useRef<HTMLAudioElement>(null);
  // a link to a moment opens the recording at that second — on a fresh page and on another moment of the same note
  useEffect(() => {
    const a = audio.current;
    if (!a || !meetingId || audioAt == null) return;
    const play = () => { a.currentTime = audioAt; void a.play().catch(() => { /* the browser may want a click first */ }); };
    if (a.readyState >= 1) play();
    else a.addEventListener("loadedmetadata", play, { once: true });
    return () => a.removeEventListener("loadedmetadata", play);
  }, [meetingId, audioAt]);
  const seek = (second: number) => {
    const a = audio.current;
    if (!a) return;
    a.currentTime = second;
    void a.play().catch(() => { /* the browser may want a click first */ });
  };
  const audioUrl = meetingId ? apiUrl(`/api/v1/comm/meetings/${meetingId}/audio`) : "";
  // the neighbours of the note in the list of the table; a deep link has none until the list is here
  const at = nav ? nav.ids.indexOf(id) : -1;
  const go = (step: number) => {
    const next = at >= 0 ? nav?.ids[at + step] : undefined;
    if (next) nav?.onOpen(next);
  };
  const title = (
    <div className="note-h">
      <div className="grow">
        {edit ? <input className="inp" value={edit.title} maxLength={200} onChange={(e) => setEdit({ ...edit, title: e.target.value })} aria-label={t("comm.note.title")} />
          : <div className="note-title">{n?.title ?? t("comm.note.aria")}</div>}
        {n && (
          <>
            <div className="small muted">
              <LevelChip level={n.level} />{notePeriod(n, lng)}
              {n.level === "meeting"
                ? meeting.data && <> · {durationText(meeting.data.durationSeconds)}</>
                : <> · {t("comm.days", { count: n.days })}, {t("comm.note.messages", { count: n.messageCount })}</>}
            </div>
            <div className="small muted"><Icon name={sourceIcon(n.source)} size={13} /> {sourceName(t, n.source)} · {noteWhen(n.lastAt, n.timePrecision, lng)}</div>
            {n.compactedFrom != null && n.compactedAt && (
              <div className="small muted">{t("comm.note.compacted", { count: n.compactedFrom, date: noteWhen(n.compactedAt, "day", lng) })}</div>
            )}
          </>
        )}
      </div>
      {n && !edit && <button className="iconbtn" onClick={() => setEdit({ title: n.title, summary: n.summary ?? "" })} aria-label={t("common.edit")}><Icon name="edit" size={16} /></button>}
      {n && <button className="iconbtn" onClick={() => setDeleting(true)} aria-label={t("common.delete")}><Icon name="trash" size={16} /></button>}
    </div>
  );
  const footer = (
    <>
      <div className="note-nav">
        <button className="btn ghost" onClick={() => go(-1)} disabled={at <= 0} aria-label={t("comm.note.prev")} title={t("comm.note.prev")}>‹</button>
        <button className="btn ghost" onClick={() => go(1)} disabled={!nav || at < 0 || at >= nav.ids.length - 1}
          aria-label={t("comm.note.next")} title={t("comm.note.next")}>›</button>
      </div>
      <button className="btn primary" onClick={onClose}>{t("common.close")}</button>
    </>
  );
  return (
    <Modal page onClose={onClose} title={title} footer={footer}>
      {note.error && <div className="err-text">{errorText(t, note.error)}</div>}
      {n && (
        <>

          {n.level === "meeting" && meeting.data && (
            <>
              <div className="meeting-player">
                <audio ref={audio} className="meeting-audio" controls preload="metadata" src={audioUrl} />
              </div>
              <a className="small muted" style={{ display: "inline-block", marginBottom: 10 }} href={audioUrl} target="_blank" rel="noreferrer">{t("comm.meetings.openAudio")} <Icon name="ext" size={11} /></a>
            </>
          )}

          <div className="lab">{t("comm.note.tags")}</div>
          <div className="tgs">
            {[...n.people, ...n.topics].map((tag) => (
              <TagChip key={tag.id} tag={tag} onClick={() => onTag(tag)} removeLabel={t("comm.note.removeTag")}
                onRemove={edit ? () => patch.mutate({ removeTags: [{ kind: tag.kind, id: tag.id }] }) : undefined} />
            ))}
          </div>
          {edit && (
            <div className="stack" style={{ marginTop: 8, gap: 6 }}>
              <form className="row" style={{ gap: 6 }} onSubmit={(e) => { e.preventDefault(); if (topic.trim()) patch.mutate({ addTags: [{ kind: "topic", name: topic.trim() }] }); }}>
                <input className="inp" style={{ flex: 1 }} value={topic} maxLength={80} onChange={(e) => setTopic(e.target.value)} placeholder={t("comm.note.addTopic")} aria-label={t("comm.note.addTopic")} />
                <button className="btn sm" disabled={!topic.trim() || patch.isPending}><Icon name="plus" size={14} /></button>
              </form>
              {/* FTR.NAB.CMN-0003 design §3.4: a person the collector missed — a participant of the meeting, an author of
                  the thread — is added by hand; a person the memory does not know yet is created from an email */}
              <NotePersonPicker onPick={(ref) => patch.mutate({ addTags: [{ kind: "person", ...ref }] })} />
            </div>
          )}

          <div className="lab">{t("comm.cols.summary")}</div>
          {edit ? (
            <>
              <textarea className="inp" rows={8} maxLength={4000} value={edit.summary} onChange={(e) => setEdit({ ...edit, summary: e.target.value })} aria-label={t("comm.cols.summary")} />
              <div className="small muted" style={{ margin: "4px 0 8px" }}>{t("comm.note.editHint")}</div>
              <div className="row" style={{ gap: 8 }}>
                <button className="btn primary sm" disabled={!edit.title.trim() || !edit.summary.trim() || patch.isPending}
                  onClick={() => patch.mutate({ ...(edit.title !== n.title ? { title: edit.title } : {}), ...(edit.summary !== n.summary ? { summary: edit.summary } : {}) })}>{t("common.save")}</button>
                <button className="btn ghost sm" onClick={() => setEdit(null)}>{t("common.cancel")}</button>
              </div>
            </>
          ) : <div className="note-text">{n.summary}</div>}
          {n.appended?.map((a) => (
            <div className="added" key={a.at}><div className="small muted">{t("comm.note.appended")} · {noteWhen(a.at, "minute", lng)}</div>{a.text}</div>
          ))}

          {n.level === "meeting" && meeting.data && <MeetingProposals meeting={meeting.data} onSeek={seek} />}

          {(n.commitments?.length ?? 0) > 0 && (
            <>
              <div className="lab">{t("comm.tabs.commitments")}</div>
              {n.commitments!.map((c) => (
                <div className="cm-wrap" key={c.id}>
                  <CommitmentRow c={c} layout="compact" />
                  {/* FTR.NAB.MEM-0003 R5: whose commitment it is — the person under the text; «я должен» needs none */}
                  {c.person && c.direction !== "mine" && (
                    <div className="cm-who"><TagChip tag={c.person} onClick={() => onTag(c.person!)} /></div>
                  )}
                </div>
              ))}
            </>
          )}

          {/* FTR.NAB.MEM-0003 R4: a meeting has a recording and a summary, not messages */}
          {n.level !== "meeting" && (
            <>
              <div className="lab">{t("comm.note.sources")}</div>
              {n.sourceUrl && (
                <div className="srcl">
                  <Icon name={sourceIcon(n.source)} size={14} />
                  <span><b>{n.source === "mail" ? t("comm.note.openThread") : t("comm.note.openChat")}</b></span>
                  <a href={n.sourceUrl} target="_blank" rel="noreferrer"><Icon name="ext" size={12} /></a>
                </div>
              )}
              {(allSources ? n.messages! : keyMessages(n)).map((m) => (
                <div className="srcl" key={m.id}>
                  <Icon name={sourceIcon(n.source)} size={14} />
                  <span>{m.author || "—"}{m.sentAt ? ` · ${noteWhen(m.sentAt, n.timePrecision, lng)}` : ""}</span>
                  {m.url && <a href={m.url} target="_blank" rel="noreferrer">{t("comm.note.open")} <Icon name="ext" size={12} /></a>}
                </div>
              ))}
              {!allSources && n.messages!.length > keyMessages(n).length && (
                <button type="button" className="linkish" onClick={() => setAllSources(true)}>{t("comm.note.allMessages", { count: n.messages!.length })}</button>
              )}
            </>
          )}
        </>
      )}
      {deleting && (
        <Modal title={t("comm.note.deleteTitle")} onClose={() => setDeleting(false)} footer={<>
          <button className="btn ghost" onClick={() => setDeleting(false)}>{t("common.cancel")}</button>
          <button className="btn danger" disabled={del.isPending} onClick={() => del.mutate()}>{t("common.delete")}</button>
        </>}>
          <p style={{ marginTop: 0 }}>{t(meeting.data ? "comm.meetings.note.deleteText" : "comm.note.deleteText")}</p>
        </Modal>
      )}
    </Modal>
  );
}

/** The proposals of a meeting (FTR.NAB.MEM-0003 R5, design §3.4): the model found them, the user says who owes
 * what and by when. The direction «subordinate» is not a choice here — the server derives it from the settings
 * of the collection; the card only hints that the chosen person is a subordinate. */
function MeetingProposals({ meeting, onSeek }: { meeting: Meeting; onSeek: (second: number) => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const toast = useToast();
  const [drafts, setDrafts] = useState<ProposalDraft[]>([]);
  const [skipped, setSkipped] = useState<Set<number>>(new Set());
  const open = meeting.proposals.filter((p) => !p.saved && !p.skipped);
  useEffect(() => { setDrafts(open.map(proposalDraft)); setSkipped(new Set()); }, [meeting]);
  const save = useMutation({
    mutationFn: () => api.post<Meeting>(`/api/v1/comm/meetings/${meeting.id}/commitments`, confirmPayload(drafts)),
    onSuccess: (m) => {
      qc.setQueryData(["comm", "meeting", meeting.id], m);
      qc.invalidateQueries({ queryKey: ["commitments"] });
      // the note keeps the saved commitments; the meeting itself is not re-read, or an older answer replaces the marks
      qc.invalidateQueries({ queryKey: ["comm", "note"] });
      toast({ kind: "ok", title: t("comm.meetings.proposal.savedCount", { count: m.proposals.filter((p) => p.saved).length }) });
    },
    onError: (e) => toast({ kind: "error", title: errorText(t, e) }),
  });
  const update = (index: number, patch: Partial<ProposalDraft>) =>
    setDrafts((all) => all.map((d) => (d.index === index ? { ...d, ...patch } : d)));
  const chosen = drafts.filter((d) => d.selected && d.text.trim()).length;
  if (!meeting.proposals.some((p) => !p.saved)) return null;
  return (
    <div className="meeting-props">
      <div className="lab">{t("comm.meetings.proposals")}</div>
      {/* FTR.NAB.MEM-0003 R5: a saved proposal is a commitment of the note below, with its person — it is not
          repeated here as «сохранено» */}
      {meeting.proposals.filter((p) => !p.saved).map((p) => {
        if (p.skipped || skipped.has(p.index)) {
          return (
            <div className="meeting-prop skipped" key={p.index}>
              <span className="dir">{t("comm.meetings.proposal.skipped")}</span>
              <b>{p.text}</b>
            </div>
          );
        }
        const d = drafts.find((x) => x.index === p.index) ?? proposalDraft(p);
        return (
          <div className="meeting-prop" key={p.index}>
            <div className="meeting-prop-h">
              <input type="checkbox" checked={d.selected} aria-label={t("comm.meetings.proposal.take")}
                onChange={(e) => update(p.index, { selected: e.target.checked })} />
              <input className="inp grow" value={d.text} maxLength={500} aria-label={t("comm.meetings.proposal.text")}
                onChange={(e) => update(p.index, { text: e.target.value })} />
            </div>
            {/* FTR.NAB.MEM-0003 R5: who owes, which person and by when — one line, as the card of a proposal */}
            <div className="meeting-prop-row">
              <div className="mini-seg"><button className={d.owe === "mine" ? "on" : ""} aria-pressed={d.owe === "mine"} onClick={() => update(p.index, { owe: "mine" })}>{t("comm.meetings.proposal.mine")}</button>
                <button className={d.owe === "person" ? "on" : ""} aria-pressed={d.owe === "person"} onClick={() => update(p.index, { owe: "person" })}>{t("comm.meetings.proposal.person")}</button></div>
              {d.owe === "person" && (
                <>
                  <PersonField value={d.personName} onPick={(personId, personName) => update(p.index, { personId, personName })} />
                  {(d.personId || d.personName) && (
                    <span className="chip">{d.personName || t("comm.person")}
                      <button type="button" className="tg-x" aria-label={t("common.remove")}
                        onClick={() => update(p.index, { personId: "", personName: "" })}><Icon name="x" size={11} /></button>
                    </span>
                  )}
                </>
              )}
              <label className="small muted prop-due">{t("comm.cm.due")}
                <input type="date" className="inp due-inp" value={d.due} onChange={(e) => update(p.index, { due: e.target.value })} />
              </label>
              {p.at != null && (
                <button type="button" className="linkish" onClick={() => onSeek(p.at!)} title={t("comm.meetings.proposal.moment")}>
                  {t("comm.meetings.proposal.moment")} · {durationText(p.at)}
                </button>
              )}
            </div>
            {d.owe === "person" && p.subordinate && p.personName && (
              <span className="small muted">{t("comm.meetings.proposal.subordinate", { name: p.personName })}</span>
            )}
          </div>
        );
      })}
      {open.some((p) => !skipped.has(p.index)) && (
        <div className="meeting-prop-actions">
          <button className="btn primary sm" disabled={chosen === 0 || save.isPending} onClick={() => save.mutate()}>{t("comm.meetings.proposal.saveSelected")}</button>
          <button className="btn ghost sm" onClick={() => setSkipped(new Set(open.map((p) => p.index)))}>{t("comm.meetings.proposal.skip")}</button>
        </div>
      )}
    </div>
  );
}

/** A person of a note, added by hand (FTR.NAB.CMN-0003 design §3.4): the people of the memory with their emails; a
 * person the memory does not know yet is created from an email, which the API requires for a tag. */
function NotePersonPicker({ onPick }: { onPick: (ref: { id: string } | { name: string }) => void }) {
  const { t } = useTranslation();
  const load = async (q: string, signal: AbortSignal): Promise<ComboItem[]> => {
    const r = await request<List<CommTag>>("GET", `/api/v1/comm/people${qs({ q, limit: 8 })}`, undefined, { signal });
    const items: ComboItem[] = r.items.map((p) => ({ id: p.id, label: p.label, hint: p.email, group: "person", icon: "user" as const }));
    const email = q.trim().toLowerCase();
    if (email.includes("@")) items.push({ id: `new:${email}`, label: t("comm.note.addPersonByEmail", { email }), group: "new", icon: "plus" as const });
    return items;
  };
  return (
    <Combobox ariaLabel={t("comm.note.addPerson")} placeholder={t("comm.note.addPerson")}
      groups={[{ id: "person", label: t("comm.people") }, { id: "new", label: t("comm.meetings.proposal.newPerson") }]}
      load={load} onSelect={(item) => (item.id.startsWith("new:") ? onPick({ name: item.id.slice(4) }) : onPick({ id: item.id }))} />
  );
}

/** The person of a proposal: a search of the memory of communications, and a name the memory does not know yet —
 * the API creates the person without an email (FTR.NAB.MEM-0003 R6). */
function PersonField({ value, onPick }: { value: string; onPick: (id: string, name: string) => void }) {
  const { t } = useTranslation();
  const load = async (q: string, signal: AbortSignal): Promise<ComboItem[]> => {
    const r = await request<List<CommTag>>("GET", `/api/v1/comm/people${qs({ q, limit: 8 })}`, undefined, { signal });
    const items: ComboItem[] = r.items.map((p) => ({ id: p.id, label: p.label, hint: p.email, group: "person", icon: "user" as const }));
    const name = q.trim();
    if (name) items.push({ id: `new:${name}`, label: t("comm.meetings.addPerson", { name }), group: "new", icon: "plus" });
    return items;
  };
  return (
    <Combobox ariaLabel={t("comm.meetings.proposal.person")} placeholder={value || t("comm.meetings.proposal.person")}
      groups={[{ id: "person", label: t("comm.people") }, { id: "new", label: t("comm.meetings.proposal.newPerson") }]}
      load={load} onSelect={(item) => (item.id.startsWith("new:") ? onPick("", item.id.slice(4)) : onPick(item.id, item.label))} />
  );
}

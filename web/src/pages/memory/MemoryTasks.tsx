import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { api, ApiError, qs, request } from "../../api/client";
import { keys } from "../../api/queries";
import type { CollectSettings, CommState, CommTag, DigestSettings, List, MemoryTask, MyChannel, Subordinate } from "../../api/types";
import { errorText } from "../../lib/errors";
import { intlLocale } from "../../lib/i18n";
import { dateTime } from "../../lib/format";
import { Combobox, Icon, Modal, Select, Switch, useToast, type ComboItem } from "@green-on-grey/ui-kit";
import { noteWhen, sourceTitle } from "./tags";
import { digestChannels } from "./digest";
import { SUBORDINATE_LIMIT, addSubordinate, cleanSubordinates, subordinateLabel } from "./subordinates";
import { useCollectIntervals } from "./intervals";

const DAYS = [1, 2, 3, 4, 5, 6, 7] as const;

type Patch = { enabled?: boolean; settings?: Partial<CollectSettings & DigestSettings> };

/** The sources the collection schedules: the catalog items. The API adds a recording of a meeting to the sources for
 *  the filter of the notes only (FTR.NAB.MEM-0003 R4): a meeting is uploaded and recognised, not collected, so a switch
 *  for it here would change nothing. */
const collectableSources = (state: CommState) => state.sources.filter((s) => s.source !== "meeting");

/** The Memory tasks tab (R13, R14, R24, design §3.1): three prepared tasks as
 * cards with a switch and settings, and deleting everything collected. */
export function MemoryTasksTab({ state }: { state: CommState }) {
  const { t, i18n } = useTranslation();
  const qc = useQueryClient();
  const toast = useToast();
  const tasks = useQuery({
    queryKey: keys.memoryTasks,
    queryFn: () => api.get<{ items: MemoryTask[] }>("/api/v1/memory-tasks"),
    refetchInterval: 30_000,
  });
  // FTR.NAB.CMN-0003 design §3.1: a digest goes to the site or to a channel the user may use — the groups decide it
  const myChannels = useQuery({ queryKey: keys.channels, queryFn: () => api.get<{ items: MyChannel[] }>("/api/v1/channels") });
  const [wizard, setWizard] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const inv = () => {
    qc.invalidateQueries({ queryKey: keys.memoryTasks });
    qc.invalidateQueries({ queryKey: ["comm"] });
    qc.invalidateQueries({ queryKey: ["tasks"] });
  };
  const fail = (e: unknown) => toast({ kind: "error", title: errorText(t, e) });
  const patch = useMutation({
    mutationFn: ({ kind, body }: { kind: MemoryTask["kind"]; body: Patch }) => api.patch<MemoryTask>(`/api/v1/memory-tasks/${kind}`, body),
    onSuccess: inv, onError: fail,
  });
  const wipe = useMutation({
    mutationFn: () => api.del("/api/v1/comm", { confirm: "all" }),
    onSuccess: () => { inv(); qc.invalidateQueries({ queryKey: ["commitments"] }); setDeleting(false); }, onError: fail,
  });
  const by = (k: MemoryTask["kind"]) => tasks.data?.items.find((x) => x.kind === k);
  const collect = by("collect"), day = by("digest_day"), week = by("digest_week");
  const set = (kind: MemoryTask["kind"]) => (body: Patch) => patch.mutate({ kind, body });
  const connected = collectableSources(state).filter((s) => s.connected);

  return (
    <>
      <div className="tcards">
        {collect && (
          <TaskCard task={collect} icon="repeat" title={t("comm.tasks.collect.title")} text={t("comm.tasks.collect.text")} busy={patch.isPending}
            onToggle={(on) => {
              if (!on) return set("collect")({ enabled: false });
              // the first switching on goes through the consent and the sources (design §3.2)
              if (!state.consentAt || collect.settings.sources.length === 0) return setWizard(true);
              set("collect")({ enabled: true });
            }}>
            {connected.length === 0 ? (
              <div className="nbar amber" style={{ marginBottom: 0 }}><Icon name="plug" /><span className="grow">{t("comm.tasks.collect.noSource")}</span><Link className="btn sm" to="/connections">{t("nav.connections")}</Link></div>
            ) : (
              <CollectSettingsForm state={state} value={collect.settings} disabled={patch.isPending} error={patch.error}
                onChange={(settings) => set("collect")({ settings })} />
            )}
            {collect.enabled && state.collect.budgetUsedPct > 0 && (
              <div className="kvrow"><span className="muted">{t("comm.tasks.collect.budget")}</span>
                <span><div className="meter"><i className={state.collect.budgetUsedPct >= 90 ? "hot" : ""} style={{ width: `${Math.min(100, state.collect.budgetUsedPct)}%` }} /></div>
                  <span className="small muted">{t("comm.tasks.collect.budgetUsed", { pct: state.collect.budgetUsedPct })}</span></span></div>
            )}
          </TaskCard>
        )}
        {day && (
          <TaskCard task={day} icon="clock" title={t("comm.tasks.day.title")} text={t("comm.tasks.day.text")} busy={patch.isPending} onToggle={(on) => set("digest_day")({ enabled: on })}>
            <div className="kvrow"><span className="muted">{t("comm.tasks.days")}</span>
              <span className="chips">
                {DAYS.map((d) => {
                  const on = day.settings.days?.includes(d) ?? false;
                  return <button key={d} type="button" className={`chip${on ? " on" : ""}`} aria-pressed={on} disabled={patch.isPending}
                    onClick={() => set("digest_day")({ settings: { days: on ? day.settings.days!.filter((x) => x !== d) : [...(day.settings.days ?? []), d] } })}>{t(`comm.tasks.dayShort.${d}`)}</button>;
                })}
              </span></div>
            <DigestFields value={day.settings} myChannels={myChannels.data?.items} disabled={patch.isPending} onChange={(settings) => set("digest_day")({ settings })} />
          </TaskCard>
        )}
        {week && (
          <TaskCard task={week} icon="clock" title={t("comm.tasks.week.title")} text={t("comm.tasks.week.text")} busy={patch.isPending} onToggle={(on) => set("digest_week")({ enabled: on })}>
            <div className="kvrow"><span className="muted">{t("comm.tasks.weekday")}</span>
              {/* a disabled fieldset stops the button of the list too, without a prop the kit does not have */}
              <fieldset disabled={patch.isPending} className="digest-select">
                <Select value={String(week.settings.weekday ?? 1)} label={t("comm.tasks.weekday")}
                  options={DAYS.map((d) => ({ value: String(d), label: t(`days.${d % 7}`) }))}
                  onChange={(v) => set("digest_week")({ settings: { weekday: Number(v) } })} />
              </fieldset></div>
            <DigestFields value={week.settings} myChannels={myChannels.data?.items} disabled={patch.isPending} onChange={(settings) => set("digest_week")({ settings })} />
          </TaskCard>
        )}
      </div>

      <div className="collected">
        <div className="grow"><b>{t("comm.tasks.collected")}</b>
          <div className="small t2">{t("comm.tasks.collectedText", { notes: state.counts.notes, commitments: state.counts.openCommitments, months: state.retentionMonths })}</div>
          {/* FTR.NAB.MEM-0001 R17: when the compaction of the user last worked */}
          <div className="small t2">{state.compact.lastAt ? t("comm.tasks.lastCompact", { date: noteWhen(state.compact.lastAt, "day", intlLocale(i18n.language)) }) : t("comm.tasks.noCompact")}</div></div>
        <button className="btn danger sm" disabled={state.counts.notes === 0 && !state.consentAt} onClick={() => setDeleting(true)}><Icon name="trash" size={15} />{t("comm.tasks.deleteAll")}</button>
      </div>

      {wizard && collect && <Wizard state={state} task={collect} onClose={() => setWizard(false)} onDone={() => { setWizard(false); inv(); }} />}
      {deleting && (
        <Modal title={t("comm.tasks.deleteAllTitle")} onClose={() => setDeleting(false)} footer={<>
          <button className="btn ghost" onClick={() => setDeleting(false)}>{t("common.cancel")}</button>
          <button className="btn danger" disabled={wipe.isPending} onClick={() => wipe.mutate()}>{t("comm.tasks.deleteAll")}</button>
        </>}>
          <p style={{ marginTop: 0 }}>{t("comm.tasks.deleteAllText", { notes: state.counts.notes, commitments: state.counts.openCommitments })}</p>
        </Modal>
      )}
    </>
  );
}

function TaskCard({ task, icon, title, text, busy, onToggle, children }: {
  task: MemoryTask; icon: "repeat" | "clock"; title: string; text: string; busy: boolean; onToggle: (on: boolean) => void; children: React.ReactNode;
}) {
  const { t, i18n } = useTranslation();
  const lng = intlLocale(i18n.language);
  return (
    <section className={`tcard${task.enabled ? "" : " off"}`} aria-label={title}>
      <div className="hd"><Icon name={icon} /><b>{title}</b><Switch on={task.enabled} disabled={busy} onChange={onToggle} label={<span className="sr-only">{title}</span>} /></div>
      <p>{text}</p>
      {task.status === "paused" && (
        <div className="nbar amber"><Icon name="pause" /><span className="grow">{t(`comm.tasks.paused.${task.pauseKind ?? "failed"}`, { defaultValue: t("comm.tasks.paused.failed") })}</span>
          <Link className="btn sm" to="/tasks">{t("nav.tasks")}</Link></div>
      )}
      {children}
      {task.enabled && task.nextRunAt && <div className="kvrow"><span className="muted">{t("tasks.cols.next")}</span><span>{dateTime(task.nextRunAt, lng)}</span></div>}
      <div className="kvrow top">
        <span className="muted">{t("tasks.cols.last", { defaultValue: "Last run" })}</span>
        {task.lastRun ? (
          <span>
            <span className={task.lastRun.status === "succeeded" ? "ok-t" : task.lastRun.status === "failed" ? "err-t" : "muted"}>
              {t(`tasks.run.${task.lastRun.status}`, { defaultValue: task.lastRun.status })}
            </span>
            <span className="small muted"> · {dateTime(task.lastRun.at, lng)}</span>
            {(task.lastRun.error || task.lastRun.summary) && (
              <div className="small muted">{task.lastRun.error ?? runSummary(t, task.lastRun.summary)}</div>
            )}
          </span>
        ) : <span className="muted">—</span>}
      </div>
    </section>
  );
}

function runSummary(t: TFunction, s: string | null): string | null {
  if (!s) return null;
  if (s === "rate_limited") return t("tasks.memory.rateLimited");
  if (s === "busy") return t("tasks.memory.busy");
  const collect = /^messages:(\d+) notes:(\d+)$/.exec(s);
  if (collect) return t("tasks.memory.collected", { messages: Number(collect[1]), notes: Number(collect[2]) });
  const items = /^items:(\d+)$/.exec(s);
  if (items) return t("tasks.memory.items", { count: Number(items[1]) });
  if (s === "nothing_to_remind") return t("tasks.memory.nothing");
  if (s === "new:0" || s === "no_sources") return t("tasks.memory.nothingNew");
  if (s.startsWith("paused:")) return t(`comm.tasks.paused.${s.slice(7)}`, { defaultValue: s });
  return s;
}

function DigestFields({ value, myChannels, disabled, onChange }: {
  value: DigestSettings; myChannels: MyChannel[] | undefined; disabled: boolean; onChange: (s: Partial<DigestSettings>) => void;
}) {
  const { t } = useTranslation();
  const channels = digestChannels(myChannels, value.channel);
  return (
    <>
      <div className="kvrow"><span className="muted">{t("comm.tasks.time")}</span>
        <input type="time" className="inp time-inp" defaultValue={value.time} disabled={disabled} aria-label={t("comm.tasks.time")}
          onBlur={(e) => { if (e.target.value && e.target.value !== value.time) onChange({ time: e.target.value }); }} /></div>
      <div className="kvrow"><span className="muted">{t("tasks.cols.channel")}</span>
        <fieldset disabled={disabled} className="digest-select">
          <Select value={value.channel} label={t("tasks.cols.channel")}
            options={channels.map((c) => ({ value: c.value, label: c.unavailable ? `${t(`channels.${c.value}`)} · ${t("comm.tasks.channelUnavailable")}` : t(`channels.${c.value}`) }))}
            onChange={(v) => onChange({ channel: v })} />
        </fieldset></div>
    </>
  );
}

function CollectSettingsForm({ state, value, disabled, error, onChange }: {
  state: CommState; value: CollectSettings; disabled: boolean; error?: unknown; onChange: (s: Partial<CollectSettings>) => void;
}) {
  const { t } = useTranslation();
  const intervals = useCollectIntervals();
  const has = (itemId: string, source: string) => value.sources.some((s) => s.itemId === itemId && s.source === source);
  return (
    <>
      <div className="kvrow top"><span className="muted">{t("comm.tasks.sources")}</span>
        <span className="stack">
          {collectableSources(state).map((s) => (
            // a source chosen and then disconnected can still be switched off, or the collection never goes on
            <Switch key={s.itemId + s.source} on={has(s.itemId, s.source)} disabled={disabled || (!s.connected && !has(s.itemId, s.source))}
              label={<>{sourceTitle(t, s)}{!s.connected && <span className="small muted"> · {t("comm.tasks.notConnected")}</span>}</>}
              onChange={(on) => onChange({ sources: on ? [...value.sources, { itemId: s.itemId, source: s.source }] : value.sources.filter((x) => !(x.itemId === s.itemId && x.source === s.source)) })} />
          ))}
        </span></div>
      <div className="kvrow"><span className="muted">{t("comm.tasks.interval")}</span>
        {/* the row of the kit keeps one height of the select with the fields of the card (R27) */}
        <div className="ctlrow lg"><fieldset disabled={disabled} className="digest-select"><Select value={value.interval} label={t("comm.tasks.interval")}
          onChange={(v) => onChange({ interval: v as CollectSettings["interval"] })}
          options={intervals.map((i) => ({ value: i, label: t(`comm.tasks.intervals.${i}`) }))} /></fieldset></div></div>
      <div className="kvrow"><span className="muted">{t("comm.tasks.hours")}</span>
        <Switch on={value.roundTheClock} disabled={disabled} onChange={(on) => onChange({ roundTheClock: on })} label={t("comm.tasks.roundTheClock")} /></div>
      <Exclusions value={value.exclusions} disabled={disabled} onChange={(exclusions) => onChange({ exclusions })} />
      {/* FTR.NAB.MEM-0005 R7, R8: commitments are opt-in and come before the subordinates block */}
      <div className="kvrow top"><span className="muted">{t("comm.tasks.collectCommitments.title")}</span>
        <span className="stack">
          <Switch on={Boolean(value.collectCommitments)} disabled={disabled}
            onChange={(on) => onChange({ collectCommitments: on })} label={t("comm.tasks.collectCommitments.switch")} />
          <span className="small muted">{t("comm.tasks.collectCommitments.hint")}</span>
        </span></div>
      {/* FTR.NAB.MEM-0002 R3, design §3.1: the block of subordinates after the exclusions */}
      <SubordinatesBlock value={value.subordinates ?? { enabled: false, people: [] }} disabled={disabled} error={error}
        collectEnabled={Boolean(value.collectCommitments)}
        onChange={(subordinates) => onChange({ subordinates })} />
      {/* one list of returned groups: a chat of VK Teams is the same whatever item reads it */}
      {value.sources.find((s) => s.source === "vkteams") && (
        <MutedGroups itemId={value.sources.find((s) => s.source === "vkteams")!.itemId} value={value.includeMuted ?? []} disabled={disabled}
          onChange={(includeMuted) => onChange({ includeMuted })} />
      )}
    </>
  );
}

/** The block «Commitments of subordinates» (FTR.NAB.MEM-0002 R3, design §3.1): a switch and up to 20 people with an
 * email from the memory of communications. Only people with an email are offered: the collector matches the
 * participants of a letter by address. A person removed or the block switched off stops new commitments of the
 * subordinates; the already collected ones stay. */
function SubordinatesBlock({ value, disabled, error, collectEnabled, onChange }: {
  value: { enabled: boolean; people: Subordinate[] }; disabled: boolean; error?: unknown; collectEnabled: boolean;
  onChange: (v: { enabled: boolean; people: Subordinate[] }) => void;
}) {
  const { t } = useTranslation();
  const chosen = value.people ?? [];
  const full = chosen.length >= SUBORDINATE_LIMIT;
  // whether the memory knows any person with an email: the empty state before the field, not after a search
  const any = useQuery({
    queryKey: ["comm", "people", "subordinates", "any"],
    enabled: value.enabled && chosen.length === 0,
    queryFn: () => api.get<List<CommTag>>("/api/v1/comm/people?hasEmail=true&limit=1"),
    staleTime: 60_000,
  });
  const known = any.data ? any.data.items.length > 0 : true;
  const load = async (q: string, signal: AbortSignal): Promise<ComboItem[]> => {
    const r = await request<List<CommTag>>("GET", `/api/v1/comm/people${qs({ q, limit: 8, hasEmail: true })}`, undefined, { signal });
    return r.items
      .filter((p) => !chosen.some((c) => c.id === p.id))
      .map((p) => ({ id: p.id, label: p.label, hint: p.email, group: "person", icon: "user" as const }));
  };
  // a change is forward only: what is already collected for a removed person stays, and a person without an email
  // is never sent — the API rejects the list with invalid_subordinate (design §3.1)
  const change = (enabled: boolean, people: Subordinate[]) => onChange({ enabled, people: cleanSubordinates(people) });
  const bad = error instanceof ApiError && error.code === "invalid_subordinate" ? error : null;
  const inactive = disabled || !collectEnabled;
  return (
    <div className="kvrow top" style={{ opacity: collectEnabled ? 1 : 0.52 }}><span className="muted">{t("comm.tasks.subordinates.title")}</span>
      <span className="stack">
        <Switch on={value.enabled} disabled={inactive} onChange={(on) => change(on, chosen)}
          label={<span className="subordinates-switch">{t("comm.tasks.subordinates.switch")}</span>} />
        {!collectEnabled && <span className="small muted">{t("comm.tasks.subordinates.needsCollectCommitments")}</span>}
        {value.enabled && (
          <>
            {chosen.length === 0 && <span className="small muted">{t("comm.tasks.subordinates.empty")}</span>}
            {chosen.length > 0 && (
              <span className="chips subordinates-chips">
                {chosen.map((p) => (
                  <span className="chip subordinates-chip" key={p.id}>
                    <span className="subordinates-who">
                      <span className="subordinates-name">{subordinateLabel(p)}</span>
                      {p.email ? <span className="small muted subordinates-email">{p.email}</span> : <span className="small err-t">{t("comm.tasks.subordinates.needsEmail")}</span>}
                    </span>
                    <button type="button" className="tg-x" disabled={inactive} aria-label={t("comm.tasks.subordinates.remove")}
                      onClick={() => change(value.enabled, chosen.filter((x) => x.id !== p.id))}><Icon name="x" size={11} /></button>
                  </span>
                ))}
              </span>
            )}
            {!full && known && (
              <fieldset disabled={inactive} className="subordinates-field">
                <Combobox ariaLabel={t("comm.tasks.subordinates.add")} placeholder={t("comm.tasks.subordinates.add")}
                  groups={[{ id: "person", label: t("comm.people") }]} load={load}
                  onSelect={(item) => change(value.enabled, addSubordinate(chosen, { id: item.id, email: item.hint ?? "", name: item.label }))} />
              </fieldset>
            )}
            <span className="small muted">{full ? t("comm.tasks.subordinates.limit") : t("comm.tasks.subordinates.hint")}</span>
            {!known && <span className="small muted">{t("comm.tasks.subordinates.none")}</span>}
            {bad && <span className="small err-t">{errorText(t, bad)}</span>}
          </>
        )}
      </span></div>
  );
}

/** The name of a returned or a found muted group: cut inside its chip, the whole name in the title (design §3.2). */
function MutedGroupName({ name }: { name: string }) {
  return <span className="muted-group-name" title={name}>{name}</span>;
}

/** The muted groups of VK Teams returned to the collection (FTR.NAB.ADM-0001
 * R8, design §3.2): muted groups are skipped unless the user returns them. The
 * field of the search stands in place from the start: with nothing returned yet
 * it is the only thing the row shows, so the way to return a group is seen
 * without opening anything. */
function MutedGroups({ itemId, value, disabled, onChange }: { itemId: string; value: string[]; disabled: boolean; onChange: (v: string[]) => void }) {
  const { t } = useTranslation();
  const [text, setText] = useState("");
  const [q, setQ] = useState("");
  const [names, setNames] = useState<Record<string, string>>({});
  // every search is a call to the source: it waits for a pause in typing
  useEffect(() => {
    const id = setTimeout(() => setQ(text.trim()), 400);
    return () => clearTimeout(id);
  }, [text]);
  const found = useQuery({
    queryKey: ["comm", "muted-groups", itemId, q],
    queryFn: () => api.get<{ items: { chatSn: string; name: string }[] }>(`/api/v1/comm/sources/${itemId}/muted-groups?q=${encodeURIComponent(q)}`),
    enabled: q !== "" || value.length > 0, // the names of the returned groups come from the same list
    placeholderData: (prev) => prev,
    staleTime: 60_000,
  });
  const nameOf = (sn: string) => names[sn] ?? found.data?.items.find((g) => g.chatSn === sn)?.name ?? sn;
  const rest = (found.data?.items ?? []).filter((g) => !value.includes(g.chatSn));
  return (
    <div className="kvrow top muted-groups"><span className="muted">{t("comm.tasks.muted.title")}</span>
      <span className="stack muted-groups-box">
        {value.length > 0 && (
          <>
            <span className="small muted">{t("comm.tasks.muted.included")}</span>
            <span className="chips">
              {value.map((sn) => (
                <span className="chip muted-group-chip" key={sn}><MutedGroupName name={nameOf(sn)} />
                  <button type="button" className="tg-x" disabled={disabled} aria-label={t("common.remove")} onClick={() => onChange(value.filter((x) => x !== sn))}><Icon name="x" size={11} /></button>
                </span>
              ))}
            </span>
          </>
        )}
        {/* the row of the kit: the search takes the height of the fields of the card (FTR.NAB.CMN-0005 R27) */}
        <div className="ctlrow lg">
          <input className="inp muted-groups-search" value={text} maxLength={100} onChange={(e) => setText(e.target.value)}
            placeholder={t("comm.tasks.muted.search")} aria-label={t("comm.tasks.muted.search")} />
        </div>
        {/* nothing under an empty field: the card keeps its height and the source is not called */}
        {q !== "" && (found.isError ? <span className="small err-t">{t("comm.tasks.muted.error")} <Link to="/connections">{t("nav.connections")}</Link></span>
          : found.isFetching ? <span className="small muted">…</span>
          : rest.length === 0 ? <span className="small muted">{t("comm.tasks.muted.none")}</span>
          : <span className="chips muted-groups-list">
              {rest.map((g) => (
                <button type="button" key={g.chatSn} className="chip muted-group-chip" disabled={disabled}
                  onClick={() => { setNames({ ...names, [g.chatSn]: g.name }); onChange([...value, g.chatSn]); setText(""); setQ(""); }}><Icon name="plus" size={11} /><MutedGroupName name={g.name} /></button>
              ))}
            </span>)}
      </span></div>
  );
}

/** What is never collected for the user (R4): senders and folders. */
function Exclusions({ value, disabled, onChange }: { value: CollectSettings["exclusions"]; disabled: boolean; onChange: (v: CollectSettings["exclusions"]) => void }) {
  const { t } = useTranslation();
  const [text, setText] = useState("");
  const [kind, setKind] = useState<"senders" | "folders" | "chats">("senders");
  const all = (["senders", "folders", "chats"] as const).flatMap((k) => value[k].map((v) => ({ k, v })));
  return (
    <div className="kvrow top"><span className="muted">{t("comm.tasks.exclusions")}</span>
      <span className="stack">
        <span className="chips">
          {all.map(({ k, v }) => (
            <span className="chip" key={k + v}>{v}
              <button type="button" className="tg-x" disabled={disabled} aria-label={t("common.remove")} onClick={() => onChange({ ...value, [k]: value[k].filter((x) => x !== v) })}><Icon name="x" size={11} /></button>
            </span>
          ))}
        </span>
        <form className="ctlrow lg" onSubmit={(e) => { e.preventDefault(); const v = text.trim(); if (v && !value[kind].includes(v)) onChange({ ...value, [kind]: [...value[kind], v] }); setText(""); }}>
          <Select value={kind} label={t("comm.tasks.exclusionKind")} onChange={(v) => setKind(v as typeof kind)}
            options={(["senders", "folders", "chats"] as const).map((k) => ({ value: k, label: t(`comm.tasks.exclusionKinds.${k}`) }))} />
          <input className="inp" style={{ flex: "1 1 140px", minWidth: 0 }} value={text} maxLength={200} onChange={(e) => setText(e.target.value)} placeholder={t(`comm.tasks.exclusionHint.${kind}`)} aria-label={t("comm.tasks.exclusions")} />
          <button className="btn" disabled={disabled || !text.trim()} aria-label={t("comm.tasks.addExclusion")}><Icon name="plus" size={14} /></button>
        </form>
        <span className="small muted">{t("comm.tasks.neverCollected")}</span>
      </span></div>
  );
}

/** The first switching on of the collection (R21, design §3.2): the consent,
 * the sources and the exclusions, the schedule. */
function Wizard({ state, task, onClose, onDone }: { state: CommState; task: MemoryTask; onClose: () => void; onDone: () => void }) {
  const intervals = useCollectIntervals();
  const { t } = useTranslation();
  const toast = useToast();
  const [step, setStep] = useState(state.consentAt ? 1 : 0);
  const [agreed, setAgreed] = useState(Boolean(state.consentAt));
  const connected = collectableSources(state).filter((s) => s.connected);
  const [settings, setSettings] = useState<CollectSettings>({
    ...task.settings,
    sources: task.settings.sources.length > 0 ? task.settings.sources : connected.map((s) => ({ itemId: s.itemId, source: s.source })),
  });
  const [day, setDay] = useState(true);
  const [week, setWeek] = useState(false);
  const finish = useMutation({
    mutationFn: async () => {
      if (!state.consentAt) await api.put("/api/v1/comm/consent", { accepted: true });
      await api.patch("/api/v1/memory-tasks/collect", { enabled: true, settings });
      if (day) await api.patch("/api/v1/memory-tasks/digest_day", { enabled: true });
      if (week) await api.patch("/api/v1/memory-tasks/digest_week", { enabled: true });
    },
    onSuccess: onDone,
    onError: (e) => toast({ kind: "error", title: errorText(t, e) }),
  });
  const steps = ["consent", "sources", "schedule"] as const;
  const canNext = step === 0 ? agreed : step === 1 ? settings.sources.length > 0 : true;
  return (
    <Modal title={t("comm.wizard.title")} onClose={onClose} wide footer={<>
      <button className="btn ghost" onClick={step === 0 ? onClose : () => setStep(step - 1)}>{step === 0 ? t("common.cancel") : t("common.back")}</button>
      {step < 2 ? <button className="btn primary" disabled={!canNext} onClick={() => setStep(step + 1)}>{t("comm.wizard.next")}</button>
        : <button className="btn primary" disabled={finish.isPending} onClick={() => finish.mutate()}>{t("comm.wizard.enable")}</button>}
    </>}>
      <ol className="wsteps">{steps.map((s, i) => <li key={s} className={i === step ? "on" : i < step ? "past" : ""} aria-current={i === step ? "step" : undefined}>{t(`comm.wizard.steps.${s}`)}</li>)}</ol>
      {step === 0 && (
        <>
          <ul className="consent">
            <li><Icon name="mail" /><span><b>{t("comm.wizard.read.title")}</b> {t("comm.wizard.read.text")}</span></li>
            <li><Icon name="brain" /><span><b>{t("comm.wizard.stored.title")}</b> {t("comm.wizard.stored.text")}</span></li>
            <li><Icon name="lock" /><span><b>{t("comm.wizard.seen.title")}</b> {t("comm.wizard.seen.text")}</span></li>
            <li><Icon name="trash" /><span><b>{t("comm.wizard.remove.title")}</b> {t("comm.wizard.remove.text")}</span></li>
          </ul>
          <label className="ck"><input type="checkbox" checked={agreed} onChange={(e) => setAgreed(e.target.checked)} /><span>{t("comm.wizard.agree")}</span></label>
        </>
      )}
      {step === 1 && (
        <>
          <CollectSettingsFormSources state={state} value={settings} onChange={(p) => setSettings({ ...settings, ...p })} />
          <Exclusions value={settings.exclusions} disabled={false} onChange={(exclusions) => setSettings({ ...settings, exclusions })} />
          <p className="small t2">{t("comm.wizard.history")}</p>
        </>
      )}
      {step === 2 && (
        <>
          <div className="kvrow top"><span className="muted">{t("comm.tasks.interval")}</span>
            <span className="chips">{intervals.map((i) => <button key={i} type="button" className={`chip${settings.interval === i ? " on" : ""}`} aria-pressed={settings.interval === i} onClick={() => setSettings({ ...settings, interval: i as CollectSettings["interval"] })}>{t(`comm.tasks.intervals.${i}`)}</button>)}</span></div>
          <div className="kvrow"><span className="muted">{t("comm.tasks.hours")}</span>
            <Switch on={settings.roundTheClock} onChange={(on) => setSettings({ ...settings, roundTheClock: on })} label={t("comm.tasks.roundTheClock")} /></div>
          <div className="kvrow top"><span className="muted">{t("comm.wizard.digests")}</span>
            <span className="stack">
              <Switch on={day} onChange={setDay} label={t("comm.wizard.digestDay")} />
              <Switch on={week} onChange={setWeek} label={t("comm.wizard.digestWeek")} />
              <span className="small muted">{t("comm.wizard.digestHint")}</span>
            </span></div>
        </>
      )}
    </Modal>
  );
}

function CollectSettingsFormSources({ state, value, onChange }: { state: CommState; value: CollectSettings; onChange: (s: Partial<CollectSettings>) => void }) {
  const { t } = useTranslation();
  const has = (itemId: string, source: string) => value.sources.some((s) => s.itemId === itemId && s.source === source);
  return (
    <div className="kvrow top"><span className="muted">{t("comm.tasks.sources")}</span>
      <span className="stack">
        {collectableSources(state).map((s) => (
          <Switch key={s.itemId + s.source} on={has(s.itemId, s.source)} disabled={!s.connected && !has(s.itemId, s.source)}
            label={<>{sourceTitle(t, s)}{!s.connected && <span className="small muted"> · {t("comm.tasks.notConnected")}</span>}</>}
            onChange={(on) => onChange({ sources: on ? [...value.sources, { itemId: s.itemId, source: s.source }] : value.sources.filter((x) => !(x.itemId === s.itemId && x.source === s.source)) })} />
        ))}
        {collectableSources(state).length === 0 && <span className="small muted">{t("comm.tasks.collect.noSource")}</span>}
      </span></div>
  );
}

import { useState } from "react";
import { useSearchParams } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { api } from "../../api/client";
import type { CommAdminSettings, ConnectionType, ModelConnection } from "../../api/types";
import { errorText } from "../../lib/errors";
import { Switch, useToast } from "@green-on-grey/ui-kit";
import { CommUsage } from "./CommUsage";

interface SourceItem { id: string; name: string; title: string; mode: string; adapter: string | null; commSource: boolean; published: boolean; commSources: { key: string; title: string }[] }

const TABS = ["settings", "stats"] as const;
type Tab = (typeof TABS)[number];

/** The memory of communications in the administration (FTR.NAB.CMN-0003 R29, FTR.NAB.MEM-0001 R25, design §3.6–3.8),
 * a section of its own with two tabs: «Settings» — whether it is allowed, the retention, the models, the limits and
 * the sources; «Statistics» — the usage of the month. Nothing here shows what is collected (R22). */
export function CommAdmin() {
  const { t } = useTranslation();
  const [sp, setSp] = useSearchParams();
  const tab: Tab = sp.get("tab") === "stats" ? "stats" : "settings";
  return (
    <>
      <h2 style={{ margin: 0 }}>{t("admin.comm.title")}</h2>
      <p className="lead">{t("admin.comm.lead")}</p>
      <div className="mtabs" role="tablist">
        {TABS.map((x) => (
          <button key={x} role="tab" aria-selected={tab === x} className={tab === x ? "on" : ""}
            onClick={() => setSp(x === "settings" ? {} : { tab: x }, { replace: true })}>{t(`admin.comm.tabs.${x}`)}</button>
        ))}
      </div>
      {tab === "settings" ? <CommSettings /> : <CommUsage />}
    </>
  );
}

/** The intervals of the collection the installation offers and the default of a new task (R13): the same setting
 *  a user sees in the form of the task. */
function Intervals() {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const toast = useToast();
  const cur = useQuery({ queryKey: ["admin", "settings", "memory-collect"], queryFn: () => api.get<CollectIntervals>("/admin/api/v1/settings/memory-collect") });
  const [edited, setEdited] = useState<CollectIntervals | null>(null);
  const save = useMutation({
    mutationFn: (v: CollectIntervals) => api.put<CollectIntervals>("/admin/api/v1/settings/memory-collect", { availableIntervals: v.availableIntervals, defaultInterval: v.defaultInterval }),
    onSuccess: (r) => {
      setEdited(r);
      qc.invalidateQueries({ queryKey: ["memory", "intervals"] });
      toast({ kind: "ok", title: t("common.saved") });
    },
    onError: (e) => toast({ kind: "error", title: errorText(t, e) }),
  });
  if (!cur.data) return null;
  const v = edited ?? cur.data;
  return (
    <>
      <div className="row" style={{ gap: 12, flexWrap: "wrap" }}>
        {ALL_INTERVALS.map((i) => {
          const on = v.availableIntervals.includes(i);
          return (
            <label key={i} className="row" style={{ gap: 6 }}>
              <input type="checkbox" checked={on} disabled={save.isPending} onChange={() => {
                const available = (on ? v.availableIntervals.filter((x) => x !== i) : [...v.availableIntervals, i])
                  .sort((a, b) => ALL_INTERVALS.indexOf(a as typeof ALL_INTERVALS[number]) - ALL_INTERVALS.indexOf(b as typeof ALL_INTERVALS[number]));
                if (available.length === 0) return; // an installation always offers one interval
                setEdited({ availableIntervals: available, defaultInterval: available.includes(v.defaultInterval) ? v.defaultInterval : available[0] });
              }} />
              {t(`comm.tasks.intervals.${i}`)}
            </label>
          );
        })}
      </div>
      <div className="row" style={{ gap: 8, marginTop: 10 }}>
        <label htmlFor="comm-def-interval" className="muted">{t("admin.comm.defaultInterval")}</label>
        <select id="comm-def-interval" className="sel" value={v.defaultInterval} disabled={save.isPending}
          onChange={(e) => setEdited({ availableIntervals: v.availableIntervals, defaultInterval: e.target.value })}>
          {v.availableIntervals.map((i) => <option key={i} value={i}>{t(`comm.tasks.intervals.${i}`)}</option>)}
        </select>
        <button className="btn primary" disabled={!edited || save.isPending} onClick={() => edited && save.mutate(edited)}>{t("common.save")}</button>
      </div>
    </>
  );
}

interface CollectIntervals { availableIntervals: string[]; defaultInterval: string }
const ALL_INTERVALS = ["15m", "1h", "4h", "1d"] as const;

/** The settings of the memory of communications: the switch, the retention in months, the models of the collection,
 * the compaction, the embeddings, the monthly limit, the limits of a run and which MCP servers are sources. */
function CommSettings() {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const toast = useToast();
  const fail = (e: unknown) => toast({ kind: "error", title: errorText(t, e) });
  const done = () => { qc.invalidateQueries({ queryKey: ["admin", "comm"] }); toast({ kind: "ok", title: t("common.saved") }); };
  const cur = useQuery({ queryKey: ["admin", "comm", "settings"], queryFn: () => api.get<CommAdminSettings>("/admin/api/v1/settings/comm") });
  const conns = useQuery({ queryKey: ["admin", "connections"], queryFn: () => api.get<{ items: ModelConnection[] }>("/admin/api/v1/model-connections") });
  const sources = useQuery({ queryKey: ["admin", "comm", "sources"], queryFn: () => api.get<{ items: SourceItem[]; adapters: string[] }>("/admin/api/v1/comm/sources") });
  const save = useMutation({ mutationFn: (body: Record<string, unknown>) => api.patch<CommAdminSettings>("/admin/api/v1/settings/comm", body), onSuccess: done, onError: fail });
  const mark = useMutation({
    mutationFn: ({ id, ...body }: { id: string; adapter?: string; commSource?: boolean }) => api.patch(`/admin/api/v1/comm/sources/${id}`, body),
    onSuccess: done, onError: fail,
  });
  const [months, setMonths] = useState<string | null>(null);
  const [limit, setLimit] = useState<string | null>(null);
  const [timeout, setTimeoutMin] = useState<string | null>(null);
  const [threads, setThreads] = useState<string | null>(null);
  const s = cur.data;
  if (!s) return null;
  const models = (conns.data?.items ?? []).filter((c) => c.enabled).flatMap((c) => c.models.map((m) => ({ value: `${c.id}|${m.id}`, label: `${c.name} · ${m.name || m.id}` })));
  const choice = (v: CommAdminSettings["model"]) => (v ? `${v.connectionId}|${v.model}` : "");
  const pick = (field: "model" | "embeddings" | "compactModel", v: string) => {
    const [connectionId, model] = v.split("|");
    save.mutate({ [field]: v ? { connectionId, model } : null });
  };
  const retention = Number(months ?? s.retentionMonths), l = Number((limit ?? String(s.monthlyLimitUsd)).replace(",", "."));
  // the model whose thinking the setting governs is the collection's (design §3.10); the setting governs the
  // compaction too
  const modelChoice = s.model;
  const conn = conns.data?.items.find((c) => c.id === modelChoice?.connectionId);
  const def = conn?.models.find((m) => m.id === modelChoice?.model);
  return (
    <>
      <div className="svc" style={{ maxWidth: 640 }}>
        <Switch on={s.enabled} disabled={save.isPending} onChange={(on) => save.mutate({ enabled: on })} label={t("admin.comm.enabled")} />
        <div className="field" style={{ marginTop: 14 }}>
          <label htmlFor="comm-ret">{t("admin.comm.retention")}</label>
          <div className="ctlrow lg">
            <input id="comm-ret" className="inp" style={{ width: 120 }} inputMode="numeric" value={months ?? String(s.retentionMonths)} onChange={(e) => setMonths(e.target.value)} />
            <span className="muted">{t("admin.comm.months")}</span>
            <button className="btn" disabled={!Number.isInteger(retention) || retention < 1 || retention > 60 || retention === s.retentionMonths || save.isPending} onClick={() => { save.mutate({ retentionMonths: retention }); setMonths(null); }}>{t("common.save")}</button>
          </div>
          <div className="hint">{t("admin.comm.retentionHint")}</div>
        </div>
        <div className="field">
          <label htmlFor="comm-model">{t("admin.comm.model")}</label>
          <select id="comm-model" className="inp" value={choice(s.model)} disabled={save.isPending} onChange={(e) => pick("model", e.target.value)}>
            <option value="">{t("admin.comm.notChosen")}</option>
            {models.map((m) => <option key={m.value} value={m.value}>{m.label}</option>)}
          </select>
          {!s.model && s.enabled && <div className="hint warn-t">{t("admin.comm.modelMissing")}</div>}
        </div>
        <div className="field">
          <label htmlFor="comm-compact">{t("admin.comm.compactModel")}</label>
          <select id="comm-compact" className="inp" value={choice(s.compactModel)} disabled={save.isPending} onChange={(e) => pick("compactModel", e.target.value)}>
            <option value="">{t("admin.comm.compactModelHint")}</option>
            {models.map((m) => <option key={m.value} value={m.value}>{m.label}</option>)}
          </select>
        </div>
        <div className="field">
          <label htmlFor="comm-emb">{t("admin.comm.embeddings")}</label>
          <select id="comm-emb" className="inp" value={choice(s.embeddings)} disabled={save.isPending || !s.vectorsAvailable} onChange={(e) => pick("embeddings", e.target.value)}>
            <option value="">{t("admin.comm.notChosen")}</option>
            {models.map((m) => <option key={m.value} value={m.value}>{m.label}</option>)}
          </select>
          <div className={`hint${s.semantic ? "" : " warn-t"}`}>
            {!s.vectorsAvailable ? t("admin.comm.noVectors") : s.semantic ? t("admin.comm.embeddingsHint") : t("admin.comm.wordsOnly")}
          </div>
        </div>
        <div className="field">
          <label htmlFor="comm-limit">{t("admin.comm.limit")}</label>
          <div className="ctlrow lg">
            <input id="comm-limit" className="inp" style={{ width: 120 }} inputMode="decimal" value={limit ?? String(s.monthlyLimitUsd)} onChange={(e) => setLimit(e.target.value)} />
            <span className="muted">USD</span>
            <button className="btn" disabled={!Number.isFinite(l) || l < 0 || l === s.monthlyLimitUsd || save.isPending} onClick={() => { save.mutate({ monthlyLimitUsd: l }); setLimit(null); }}>{t("common.save")}</button>
          </div>
          <div className="hint">{t("admin.comm.limitHint")}</div>
        </div>
        <h4 style={{ margin: "18px 0 6px" }}>{t("admin.comm.collectTitle")}</h4>
        <CollectLimit id="comm-timeout" label={t("admin.comm.runTimeout")} unit={t("admin.comm.minutes")} hint={t("admin.comm.runTimeoutHint")}
          value={s.runTimeoutMinutes} fallback={s.defaults.runTimeoutMinutes} max={120} draft={timeout} setDraft={setTimeoutMin}
          busy={save.isPending} onSave={(v) => save.mutate({ runTimeoutMinutes: v })} />
        <CollectLimit id="comm-threads" label={t("admin.comm.batchThreads")} hint={t("admin.comm.batchThreadsHint")}
          value={s.batchThreads} fallback={s.defaults.batchThreads} max={100} draft={threads} setDraft={setThreads}
          busy={save.isPending} onSave={(v) => save.mutate({ batchThreads: v })} />
        {modelChoice && conn && (
          <ThinkingOff value={s.thinkingOff} type={conn.type} reasoning={def ? def.reasoning : true} busy={save.isPending}
            onSave={(v) => save.mutate({ thinkingOff: v })} />
        )}
      </div>

      {/* FTR.NAB.CMN-0003 R13: the intervals of the collection the installation offers and their default */}
      <h4 style={{ margin: "22px 0 6px" }}>{t("admin.comm.intervals")}</h4>
      <p className="small muted" style={{ margin: "0 0 8px" }}>{t("admin.comm.intervalsHint")}</p>
      <Intervals />

      <h4 style={{ margin: "22px 0 6px" }}>{t("admin.comm.sources")}</h4>
      <p className="small muted" style={{ marginTop: 0 }}>{t("admin.comm.sourcesHint")}</p>
      <div style={{ overflowX: "auto", maxWidth: 760 }}>
        <table className="t">
          <thead><tr><th>{t("admin.comm.server")}</th><th>{t("admin.comm.adapter")}</th><th>{t("admin.comm.gives")}</th><th>{t("admin.comm.isSource")}</th></tr></thead>
          <tbody>
            {sources.data?.items.filter((x) => x.mode === "personal").map((x) => (
              <tr key={x.id}>
                <td><b>{x.title || x.name}</b>{!x.published && <div className="small muted">{t("admin.comm.unpublished")}</div>}</td>
                <td>
                  <select className="sel" value={x.adapter ?? ""} disabled={mark.isPending || x.commSource} onChange={(e) => mark.mutate({ id: x.id, adapter: e.target.value })} aria-label={t("admin.comm.adapter")}>
                    <option value="">—</option>
                    {sources.data!.adapters.map((a) => <option key={a} value={a}>{a}</option>)}
                  </select>
                </td>
                <td className="small">{x.commSources.map((c) => c.title).join(", ") || "—"}</td>
                <td><Switch on={x.commSource} disabled={mark.isPending || !x.adapter} onChange={(on) => mark.mutate({ id: x.id, commSource: on })} label={<span className="sr-only">{t("admin.comm.isSource")}</span>} /></td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

    </>
  );
}

/** A limit of the collection the administrator sets over the value of the installation (FTR.NAB.CMN-0003
 * decision 52): an integer from 1 to max; "reset" returns the value of the installation (null). */
function CollectLimit({ id, label, unit, hint, value, fallback, max, draft, setDraft, busy, onSave }: {
  id: string; label: string; unit?: string; hint: string; value: number | null; fallback: number; max: number;
  draft: string | null; setDraft: (v: string | null) => void; busy: boolean; onSave: (v: number | null) => void;
}) {
  const { t } = useTranslation();
  const shown = draft ?? String(value ?? fallback);
  const n = Number(shown);
  const valid = Number.isInteger(n) && n >= 1 && n <= max;
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      <div className="row" style={{ gap: 8 }}>
        <input id={id} className="inp" style={{ width: 120 }} inputMode="numeric" value={shown} onChange={(e) => setDraft(e.target.value)} />
        {unit && <span className="muted">{unit}</span>}
        <button className="btn" disabled={!valid || n === (value ?? fallback) || busy} onClick={() => { onSave(n); setDraft(null); }}>{t("common.save")}</button>
        {value !== null && <button className="btn ghost" disabled={busy} onClick={() => { onSave(null); setDraft(null); }}>{t("admin.comm.reset")}</button>}
      </div>
      <div className="hint">{hint} {t("admin.comm.byDefault", { value: fallback })}</div>
    </div>
  );
}

/** A switch the model cannot move: the public GigaChat API does not manage the thinking, and a model without
 * reasoning has nothing to switch off (FTR.NAB.CMN-0003 design §3.10). */
function ThinkingDisabled({ hint }: { hint: string }) {
  const { t } = useTranslation();
  return (
    <div className="field">
      <Switch on={false} disabled onChange={() => {}} label={t("admin.comm.thinkingOff")} />
      <div className="hint">{hint}</div>
    </div>
  );
}

/** The setting of the thinking of the models of the memory (FTR.NAB.CMN-0003 R29, design §3.10, decision 26;
 * FTR.NAB.MEM-0001 R14): it governs the collection and the compaction. DeepSeek and Z.AI switch the thinking off
 * by their own parameter; an OpenAI-compatible connection chooses the way; the public GigaChat API does not let
 * Nabu manage it, so the switch is not interactive there (tech, decision 58). */
function ThinkingOff({ value, type, reasoning, busy, onSave }: {
  value: CommAdminSettings["thinkingOff"]; type: ConnectionType; reasoning: boolean; busy: boolean;
  onSave: (v: CommAdminSettings["thinkingOff"]) => void;
}) {
  const { t } = useTranslation();
  if (type === "gigachat") {
    return <ThinkingDisabled hint={t("admin.comm.thinkingGigachat")} />;
  }
  if (!reasoning) {
    return <ThinkingDisabled hint={t("admin.comm.thinkingNoReasoning")} />;
  }
  const own = type === "deepseek" || type === "zai";
  const way = value === "chat-template" || value === "reasoning-effort" ? value : null;
  // null is the default of the type: off for DeepSeek and Z.AI, allowed for the others
  const on = way !== null || (own && (value === null || value === "provider"));
  const toggle = (next: boolean) => onSave(next ? (own ? "provider" : way ?? "chat-template") : "allow");
  return (
    <div className="field">
      <Switch on={on} disabled={busy} onChange={toggle} label={t("admin.comm.thinkingOff")} />
      {on && !own && (
        <>
          <label htmlFor="comm-thinking" style={{ marginTop: 8 }}>{t("admin.comm.thinkingWay")}</label>
          <select id="comm-thinking" className="inp" value={way ?? "chat-template"} disabled={busy}
            onChange={(e) => onSave(e.target.value as NonNullable<CommAdminSettings["thinkingOff"]>)}>
            <option value="chat-template">{t("admin.comm.thinkingChatTemplate")}</option>
            <option value="reasoning-effort">{t("admin.comm.thinkingReasoningEffort")}</option>
          </select>
        </>
      )}
      {on && own && <div className="hint">{t("admin.comm.thinkingProvider")}</div>}
      <div className="hint">{on ? t("admin.comm.thinkingHint") : t("admin.comm.thinkingAllowHint")}</div>
    </div>
  );
}

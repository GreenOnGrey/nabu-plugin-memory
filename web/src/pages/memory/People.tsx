import { useEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Empty, Icon, Loading, Modal, SidePanel, useToast } from "@green-on-grey/ui-kit";
import { api, ApiError, qs } from "../../api/client";
import type { MergeResult, PeoplePage, PersonDetail, PersonReview, PersonSummary, PersonTopic, SimilarPerson } from "../../api/types";
import { errorText } from "../../lib/errors";
import { intlLocale } from "../../lib/i18n";
import { dateTime } from "../../lib/format";

const local = {
  list: { borderTop: "1px solid var(--border)" } as const,
  row: {
    display: "grid", gridTemplateColumns: "minmax(180px, 260px) minmax(0, 1fr) auto", gap: 16,
    alignItems: "center", padding: "12px 6px", borderBottom: "1px solid var(--border)", cursor: "pointer", textAlign: "left",
    width: "100%", background: "none", color: "inherit", borderLeft: 0, borderRight: 0, borderTop: 0,
  } as const,
  who: { minWidth: 0 } as const,
  topics: { display: "flex", flexWrap: "wrap", gap: 5 } as const,
  date: { fontSize: 13, color: "var(--text-2)", whiteSpace: "nowrap" } as const,
  section: { display: "flex", flexDirection: "column", gap: 8 } as const,
  sectionTitle: { fontSize: 12, fontWeight: 600, color: "var(--muted)", textTransform: "uppercase", letterSpacing: ".04em" } as const,
  email: { display: "flex", alignItems: "center", gap: 7, fontSize: 14 } as const,
  cloud: { display: "flex", flexWrap: "wrap", gap: 7, alignItems: "center" } as const,
  review: { background: "var(--surface-2)", borderRadius: "var(--r-m)", padding: "12px 13px", color: "var(--text-2)", fontSize: 14 } as const,
  candidate: { display: "flex", alignItems: "center", gap: 10, border: "1px solid var(--border)", borderRadius: "var(--r-m)", padding: "9px 10px" } as const,
  modalPair: { display: "grid", gridTemplateColumns: "1fr 32px 1fr", gap: 8, alignItems: "center" } as const,
  mergeBox: { border: "1px solid var(--border)", borderRadius: "var(--r-m)", padding: "10px 12px" } as const,
  mergeBoxPrimary: { borderColor: "var(--violet)", background: "var(--violet-soft)" } as const,
  warn: { background: "var(--amber-soft)", color: "var(--amber)", borderRadius: "var(--r-m)", padding: "9px 11px", fontSize: 13 } as const,
  info: { background: "var(--surface-2)", borderRadius: "var(--r-m)", padding: "9px 11px", fontSize: 13, color: "var(--text-2)" } as const,
  err: { color: "var(--red)", fontSize: 13 } as const,
};

function topicTitle(t: PersonTopic, lng: string): string {
  const parts = [];
  if (t.count) parts.push(t.count);
  if (t.lastAt) parts.push(dateTime(t.lastAt, lng));
  return parts.join(" · ");
}

const TOPIC_PALETTES: [string, string][] = [
  ["#7c3aed", "#a855f7"],
  ["#6d4aff", "#8b5cf6"],
  ["#8b5cf6", "#d946ef"],
  ["#5b21b6", "#818cf8"],
  ["#9333ea", "#6366f1"],
  ["#a21caf", "#7c3aed"],
];

function topicPalette(name: string): [string, string] {
  let h = 0;
  for (let i = 0; i < name.length; i++) h = (h * 31 + name.charCodeAt(i)) >>> 0;
  return TOPIC_PALETTES[h % TOPIC_PALETTES.length];
}

/** A topic pill of the cloud (FTR.NAB.MEM-0005 R2): its size follows the
 * number of notes, and the violet palette varies by the topic name. */
function topicStyle(topic: PersonTopic, max: number): CSSProperties {
  const [from, to] = topicPalette(topic.name);
  const share = Math.min(1, (topic.count ?? 1) / Math.max(1, max));
  return {
    display: "inline-flex", alignItems: "center", gap: 6, borderRadius: 999,
    padding: `${Math.round(4 + share * 3)}px ${Math.round(10 + share * 5)}px`,
    fontSize: Math.round(12 + share * 5), fontWeight: share >= 0.6 ? 600 : 500, lineHeight: 1.15,
    color: `color-mix(in srgb, ${from} 72%, var(--text))`,
    background: `linear-gradient(135deg, color-mix(in srgb, ${from} 28%, var(--surface)), color-mix(in srgb, ${to} 13%, var(--surface)))`,
    border: `1px solid color-mix(in srgb, ${from} 55%, transparent)`,
    boxShadow: `0 1px 0 color-mix(in srgb, ${from} 10%, transparent)`,
    whiteSpace: "nowrap", maxWidth: "100%",
  };
}

/** The People tab (FTR.NAB.MEM-0005 R1, R2): people from collected notes,
 * sorted by the last communication, with a right-hand person card. */
export function PeopleTab({ personId, onOpen, onClose, onTasks }: {
  personId: string; onOpen: (id: string) => void; onClose: () => void; onTasks: () => void;
}) {
  const { t, i18n } = useTranslation();
  const lng = intlLocale(i18n.language);
  const [q, setQ] = useState("");
  const sentinel = useRef<HTMLDivElement | null>(null);
  const list = useInfiniteQuery({
    queryKey: ["people", q],
    initialPageParam: null as string | null,
    queryFn: ({ pageParam }) => api.get<PeoplePage>(`/api/v1/people${qs({ q, cursor: pageParam ?? undefined, limit: 50 })}`),
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });
  const items = useMemo<PersonSummary[]>(() => (list.data?.pages ?? []).flatMap((p) => p.items), [list.data]);
  useEffect(() => {
    const el = sentinel.current;
    if (!el || !list.hasNextPage || list.isFetchingNextPage) return;
    const obs = new IntersectionObserver((entries) => {
      if (entries[0]?.isIntersecting) void list.fetchNextPage();
    }, { rootMargin: "120px" });
    obs.observe(el);
    return () => obs.disconnect();
  }, [list.hasNextPage, list.isFetchingNextPage, list.fetchNextPage, items.length]);

  const firstLoading = list.isLoading;
  return (
    <>
      <div className="ctlrow" style={{ marginBottom: 12 }}>
        <div className="search">
          <Icon name="search" />
          <input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t("people.search")} aria-label={t("people.search")} />
        </div>
        {q && <button className="btn sm ghost" onClick={() => setQ("")}>{t("people.notFound.clear")}</button>}
      </div>
      {firstLoading && <Loading />}
      {!firstLoading && list.error && items.length === 0 && (
        <Empty icon="alert" title={t("people.loadError.title")}>{t("people.loadError.text")}
          <div style={{ marginTop: 12 }}><button className="btn" onClick={() => void list.refetch()}>{t("people.retry")}</button></div>
        </Empty>
      )}
      {!firstLoading && !list.error && items.length === 0 && !q && (
        <Empty icon="users" title={t("people.empty.title")}>{t("people.empty.text")}
          <div style={{ marginTop: 12 }}><button className="btn primary" onClick={onTasks}>{t("people.empty.action")}</button></div>
        </Empty>
      )}
      {!firstLoading && !list.error && items.length === 0 && q && (
        <Empty icon="search" title={t("people.notFound.title")}>{t("people.notFound.text")}
          <div style={{ marginTop: 12 }}><button className="btn" onClick={() => setQ("")}>{t("people.notFound.clear")}</button></div>
        </Empty>
      )}
      {items.length > 0 && (
        <div style={local.list}>
          {items.map((p) => (
            <button key={p.id} type="button" style={local.row} onClick={() => onOpen(p.id)}>
              <span style={local.who}>
                <b style={{ display: "block" }}>{p.name || p.primaryEmail || "—"}</b>
                {p.primaryEmail && <span style={{ fontSize: 12, color: "var(--muted)" }}>{p.primaryEmail}</span>}
              </span>
              <span style={local.topics}>
                {p.topics.map((topic) => <span key={topic.id} className="chip v">{topic.name}</span>)}
              </span>
              <span style={local.date}>{p.lastAt ? dateTime(p.lastAt, lng) : ""}</span>
            </button>
          ))}
        </div>
      )}
      <div ref={sentinel} style={{ textAlign: "center", color: "var(--muted)", fontSize: 13, padding: 12 }}>
        {list.isFetchingNextPage && t("people.loadingMore")}
      </div>
      {list.isFetchNextPageError && (
        <div style={{ ...local.err, textAlign: "center" }}>
          {errorText(t, list.error)} <button className="btn sm" onClick={() => void list.fetchNextPage()}>{t("people.retry")}</button>
        </div>
      )}
      {personId && <PersonCard id={personId} onClose={onClose} onOpen={onOpen} />}
    </>
  );
}

function reviewBusy(r: PersonReview | undefined): boolean {
  return r?.status === "pending" || r?.status === "running";
}

function PersonCard({ id, onClose, onOpen }: { id: string; onClose: () => void; onOpen: (id: string) => void }) {
  const { t, i18n } = useTranslation();
  const lng = intlLocale(i18n.language);
  const qc = useQueryClient();
  const toast = useToast();
  const [name, setName] = useState("");
  const [syncedFor, setSyncedFor] = useState("");
  const [closeAsk, setCloseAsk] = useState(false);
  const [mergeWith, setMergeWith] = useState<SimilarPerson | null>(null);
  const detail = useQuery({
    queryKey: ["person", id],
    queryFn: () => api.get<PersonDetail>(`/api/v1/people/${id}`),
    retry: false,
    refetchInterval: (query) => (reviewBusy(query.state.data?.review) ? 3000 : false),
  });
  const d = detail.data;
  useEffect(() => {
    if (d && syncedFor !== d.id) {
      setName(d.name);
      setSyncedFor(d.id);
    }
  }, [d?.id, d?.name, syncedFor]);
  const dirty = Boolean(d && name.trim() !== d.name);
  const inv = () => {
    qc.invalidateQueries({ queryKey: ["people"] });
    qc.invalidateQueries({ queryKey: ["person", id] });
  };
  const save = useMutation({
    mutationFn: () => api.patch<PersonDetail>(`/api/v1/people/${id}`, { name: name.trim() }),
    onSuccess: (next) => {
      qc.setQueryData(["person", id], next);
      setName(next.name);
      qc.invalidateQueries({ queryKey: ["people"] });
      toast({ kind: "ok", title: t("people.card.saved") });
    },
  });
  const refresh = useMutation({
    mutationFn: () => api.post<{ status: string }>(`/api/v1/people/${id}/review/refresh`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["person", id] }),
    onError: (e) => toast({ kind: "error", title: errorText(t, e) }),
  });
  const requestClose = () => {
    if (dirty) setCloseAsk(true);
    else onClose();
  };
  if (detail.error) {
    const notFound = detail.error instanceof ApiError && detail.error.status === 404;
    return (
      <SidePanel title={t(notFound ? "people.card.changedTitle" : "people.card.loadErrorTitle")} onClose={onClose} closeLabel={t("common.close")}>
        <Empty icon="users" title={t(notFound ? "people.card.changedTitle" : "people.card.loadErrorTitle")}>
          {t(notFound ? "people.card.changedText" : "people.card.loadErrorText")}
          <div style={{ marginTop: 12 }}>
            <button className="btn" onClick={() => { qc.invalidateQueries({ queryKey: ["people"] }); onClose(); }}>{t("people.card.refreshList")}</button>
          </div>
        </Empty>
      </SidePanel>
    );
  }
  const review = d?.review;
  const busy = reviewBusy(review);
  const maxTopic = Math.max(1, ...(d?.topics ?? []).map((x) => x.count ?? 1));
  const blockedText = review?.refreshBlockedReason === "comm_disabled"
    ? t("people.review.blocked.comm_disabled")
    : review?.refreshBlockedReason === "model_not_configured" ? t("people.review.blocked.model_not_configured") : "";
  return (
    <>
      <SidePanel
        title={d?.name || "…"}
        subtitle={d?.lastAt ? t("people.card.lastContact", { date: dateTime(d.lastAt, lng) }) : undefined}
        onClose={requestClose}
        closeLabel={t("common.close")}
        label={t("people.card.label")}
      >
        {!d ? <Loading /> : (
          <div style={{ display: "flex", flexDirection: "column", gap: 18 }}>
            <section style={local.section}>
              <span style={local.sectionTitle}>{t("people.card.nameLabel")}</span>
              <div style={{ display: "flex", gap: 8, alignItems: "stretch" }}>
                <input className="inp" style={{ height: 40, flex: 1, minWidth: 0, boxSizing: "border-box" }} value={name} maxLength={200}
                  onChange={(e) => setName(e.target.value)} aria-label={t("people.card.nameLabel")} />
                <button className="btn primary" style={{ height: 40, flex: "none", boxSizing: "border-box" }} disabled={!dirty || !name.trim() || save.isPending} onClick={() => save.mutate()}>
                  {save.isPending ? t("people.card.saving") : t("people.card.save")}
                </button>
              </div>
              {save.error && <span style={local.err}>{errorText(t, save.error)}</span>}
            </section>

            <section style={local.section}>
              <span style={local.sectionTitle}>{t("people.card.emails")}</span>
              {d.emails.length === 0 && <span className="small muted">—</span>}
              {d.emails.map((email, i) => (
                <span key={email} style={local.email}>
                  <Icon name="mail" size={15} /> {email} {i === 0 && d.emails.length > 1 && <span className="small muted">{t("people.card.primaryEmail")}</span>}
                </span>
              ))}
            </section>

            <section style={local.section}>
              <span style={local.sectionTitle}>{t("people.card.topics")}</span>
              {d.topics.length === 0 ? <span className="small muted">{t("people.card.topicsEmpty")}</span> : (
                <div style={{ ...local.cloud, gap: 8, alignItems: "center", padding: "2px 0" }}>
                  {d.topics.map((topic) => {
                    const palette = topicPalette(topic.name);
                    return (
                      <span key={topic.id} title={topicTitle(topic, lng)} style={topicStyle(topic, maxTopic)}>
                        <span style={{ overflow: "hidden", textOverflow: "ellipsis" }}>{topic.name}</span>
                        {(topic.count ?? 1) > 1 && (
                          <span style={{
                            fontSize: 10, fontWeight: 600, lineHeight: "16px", minWidth: 16, height: 16, padding: "0 4px",
                            borderRadius: 999, textAlign: "center",
                            background: `color-mix(in srgb, ${palette[0]} 18%, transparent)`,
                          }}>{topic.count}</span>
                        )}
                      </span>
                    );
                  })}
                </div>
              )}
            </section>

            <section style={local.section}>
              <span style={local.sectionTitle}>{t("people.card.reviewTitle")}</span>
              <div style={{ ...local.review, opacity: busy && review?.summary ? 0.82 : 1 }}>
                {review?.summary ? (
                  <p style={{ margin: "0 0 8px" }}>{review.summary}</p>
                ) : busy ? (
                  <p style={{ margin: "0 0 8px", color: "var(--muted)" }}>{t("people.review.building")}</p>
                ) : review?.status === "failed" ? (
                  <p style={{ margin: "0 0 8px", color: "var(--muted)" }}>{t("people.review.none")}</p>
                ) : (
                  <p style={{ margin: "0 0 8px", color: "var(--muted)" }}>{t("people.review.none")}</p>
                )}
                {review?.status === "failed" && review.error && <div style={{ ...local.err, marginBottom: 8 }}>{t("people.review.error", { error: review.error })}</div>}
                <div style={{ display: "flex", alignItems: "center", gap: 8, fontSize: 12, color: "var(--muted)" }}>
                  {busy && review?.summary && <span className="chip v">{t("people.review.updating")}</span>}
                  {review?.updatedAt && <span>{t("people.review.updated", { date: dateTime(review.updatedAt, lng) })}</span>}
                  <span style={{ flex: 1 }} />
                  <button className="btn sm ghost" disabled={!review?.canRefresh || busy || refresh.isPending} onClick={() => refresh.mutate()}>
                    <Icon name="refresh" size={14} /> {t("people.review.refresh")}
                  </button>
                </div>
                {!review?.canRefresh && blockedText && <div className="small muted" style={{ marginTop: 6 }}>{blockedText}</div>}
              </div>
            </section>

            {d.suggestions.length > 0 && (
              <section style={local.section}>
                <span style={local.sectionTitle}>{t("people.similar.title")}</span>
                <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
                  {d.suggestions.map((s) => (
                    <div key={s.person.id} style={local.candidate}>
                      <div style={{ flex: 1, minWidth: 0 }}>
                        <b style={{ display: "block", fontSize: 14 }}>{s.person.name}</b>
                        <span className="small muted">{s.person.primaryEmail}</span>
                        <span className="chip v" style={{ marginLeft: 6 }}>{t(`people.similar.reason.${s.reason}`)}</span>
                      </div>
                      <button className="btn sm" onClick={() => setMergeWith(s)}>{t("people.merge.action")}</button>
                    </div>
                  ))}
                </div>
              </section>
            )}
          </div>
        )}
      </SidePanel>
      {closeAsk && (
        <Modal title={t("people.close.title")} onClose={() => setCloseAsk(false)} footer={<>
          <button className="btn ghost" onClick={() => setCloseAsk(false)}>{t("people.close.keep")}</button>
          <button className="btn danger" onClick={() => { setCloseAsk(false); onClose(); }}>{t("people.close.confirm")}</button>
        </>}>
          <p style={{ marginTop: 0 }}>{t("people.close.text")}</p>
        </Modal>
      )}
      {mergeWith && d && (
        <MergeModal self={d} other={mergeWith} onClose={() => setMergeWith(null)} onDone={(primaryId) => {
          setMergeWith(null);
          qc.invalidateQueries({ queryKey: ["people"] });
          if (primaryId !== id) onOpen(primaryId);
          else inv();
          toast({ kind: "ok", title: t("people.merge.done") });
        }} />
      )}
    </>
  );
}

function MergeModal({ self, other, onClose, onDone }: {
  self: PersonDetail; other: SimilarPerson; onClose: () => void; onDone: (primaryId: string) => void;
}) {
  const { t } = useTranslation();
  const [primary, setPrimary] = useState<"self" | "other">("self");
  const join = useMutation({
    mutationFn: () => {
      const survivor = primary === "self" ? self.id : other.person.id;
      const victim = primary === "self" ? other.person.id : self.id;
      return api.post<MergeResult>(`/api/v1/people/${survivor}/merge`, { otherId: victim });
    },
    onSuccess: (r) => onDone(r.primaryId),
  });
  const moving = primary === "self"
    ? (other.counts ?? self.counts ?? { notes: 0, topics: 0, commitments: 0, emails: 0 })
    : (self.counts ?? { notes: 0, topics: 0, commitments: 0, emails: 0 });
  const primaryPerson = primary === "self" ? { name: self.name, email: self.emails[0] } : { name: other.person.name, email: other.person.primaryEmail };
  const joinPerson = primary === "self" ? { name: other.person.name, email: other.person.primaryEmail } : { name: self.name, email: self.emails[0] };
  return (
    <Modal title={t("people.merge.title")} onClose={() => { if (!join.isPending) onClose(); }} footer={<>
      <button className="btn ghost" disabled={join.isPending} onClick={onClose}>{t("people.merge.cancel")}</button>
      <button className="btn primary" disabled={join.isPending} onClick={() => join.mutate()}>{join.isPending ? t("people.merge.busy") : t("people.merge.confirm")}</button>
    </>}>
      <div style={{ display: "flex", flexDirection: "column", gap: 12 }}>
        <div style={local.modalPair}>
          <div style={{ ...local.mergeBox, ...local.mergeBoxPrimary }}>
            <div className="small muted">{t("people.merge.stays")}</div>
            <b>{primaryPerson.name}</b><div className="small muted">{primaryPerson.email}</div>
          </div>
          <div style={{ textAlign: "center", color: "var(--muted)" }}>→</div>
          <div style={local.mergeBox}>
            <div className="small muted">{t("people.merge.joins")}</div>
            <b>{joinPerson.name}</b><div className="small muted">{joinPerson.email}</div>
          </div>
        </div>
        <div style={local.info}>
          <label style={{ display: "flex", alignItems: "center", gap: 8, cursor: "pointer" }}>
            <input type="radio" checked={primary === "other"} onChange={() => setPrimary(primary === "self" ? "other" : "self")} />
            {t("people.merge.swap")}
          </label>
        </div>
        <div style={local.info}>
          {t("people.merge.moved", { notes: moving.notes, topics: moving.topics, commitments: moving.commitments, emails: moving.emails })}
        </div>
        <div style={local.warn}>{t("people.merge.warning")}</div>
        {join.error && <div style={local.err}>{errorText(t, join.error)}</div>}
      </div>
    </Modal>
  );
}

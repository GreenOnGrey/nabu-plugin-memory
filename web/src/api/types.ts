// Types mirror the JSON of nabu-core (FTR.NAB.CMN-0001 tech §2–5).
import type { ChatSubagent } from "@green-on-grey/ui-kit/chat";

export type Tone = "business" | "friendly" | "brief" | "mentor";
export const TONES: Tone[] = ["business", "friendly", "brief", "mentor"];

export interface PublicConfig {
  authProvider: "github" | "oidc";
  providerLabel: string;
  allowedOrg?: string;
  languages: string[];
  defaultLanguage: string;
  uploadMaxBytes: number;
  voice: boolean;
  /** Live dictation of the site (FTR.NAB.CHAT-0007 R3, R4): disabled — the voice is recorded as a file;
   *  `languages` are the languages of the engine of the stand (gigaam — ru and en, whisper — all). */
  voiceStream?: { enabled: boolean; languages: string[] };
  /** The limit of a recording (FTR.NAB.CHAT-0001 R20); 0 or missing — 300. */
  voiceMaxSeconds?: number;
  /** An answer older than this is not being written any more (FTR.NAB.CHAT-0004 R13);
   * 0 or missing — 1860 (the turn of 30 minutes and its end). */
  turnStaleSeconds?: number;
  spaces: boolean;
  channels: Record<string, boolean>;
  version: string;
  /** Documents and spreadsheets open in the preview (FTR.NAB.CHAT-0003 R22). */
  previewOffice?: boolean;
  /** FTR.NAB.PLG-0001: enabled plugins available to the user and the top bar order. */
  plugins?: PluginInfo[];
  menu?: PluginMenuItem[];
}

export interface PluginSection {
  key: string;
  path?: string;
  labelKey: string;
  icon?: string;
  order?: number;
}

export interface PluginInfo {
  id: string;
  name: string;
  version: string;
  ui: {
    entry: string;
    uiKit: string;
    sections: PluginSection[];
    adminSections: PluginSection[];
  };
}

export interface PluginMenuItem {
  key: string;
  href: string;
  labelKey?: string;
  label?: string;
  kind: "core" | "plugin";
  pluginId?: string;
}

export interface AdminPlugin {
  id: string;
  name: string;
  version: string;
  apiVersion: string;
  uiKit: string;
  status: "running" | "disabled" | "error" | "incompatible";
  error: string | null;
  enabled: boolean;
  adminPath: string | null;
  uiEntry: string;
}

/** A channel in the Connections of a user (FTR.NAB.CMN-0002 tech §3). */
export interface MyChannel {
  kind: "telegram" | "vkteams" | "email";
  available: boolean;
  reason: "always" | "all_users" | "user" | "group" | "disabled";
  binding?: { account: string; boundAt: string };
  keyIssuedAt?: string;
  address?: string;
}

export interface Me {
  id: string;
  email: string;
  name: string;
  avatarUrl?: string;
  isAdmin: boolean;
  language: string;
  theme: string;
  timezone: string;
  channels: MyChannel[];
}

/** The capabilities of a model as the user sees them (FTR.NAB.CHAT-0001 R8, R16). */
export interface ModelCaps {
  image: boolean;
  tools: boolean;
  reasoning: boolean;
  contextWindow: number;
}

export interface AvailableModel {
  connectionId: string;
  model: string;
  name: string;
  connection: string;
  caps: ModelCaps;
  /** FTR.NAB.CHAT-0001 R16: what a million tokens cost, US dollars; absent when Nabu does not know the price. */
  price?: { input: number; output: number; cacheRead: number; cacheWrite: number };
}

/** The fill of the context window of a conversation (FTR.NAB.CHAT-0001 R3). */
export interface ContextFill {
  tokens: number;
  window: number;
}

export interface Agent {
  name: string;
  tone: Tone;
  model: AvailableModel | null;
  defaultModel: AvailableModel | null;
  /** The user chose the model; false — the default one. */
  chosen: boolean;
  availableModels: AvailableModel[];
  /** The fill of the context of the main conversation. */
  context: ContextFill;
}

/** A skill the user may call (FTR.NAB.CHAT-0001 R4). */
export interface Skill {
  name: string;
  description: string;
  itemId: string;
  itemTitle: string;
  /** FTR.NAB.SPC-0001: catalog or own (a personal skill). */
  source?: "catalog" | "own";
}

/** An event of a conversation (FTR.NAB.CHAT-0001 R1, R2, R16). */
export type ChatEventData =
  | { kind: "reset" }
  | { kind: "compact"; auto?: boolean; tokensBefore: number; tokensAfter: number; summary?: string }
  | { kind: "model"; connectionId?: string; model: string; name?: string };

export interface List<T> {
  items: T[];
  nextCursor?: string | null;
  total?: number;
  nextOffset?: number | null;
}

export interface Conversation {
  id: string;
  kind: "main" | "topic";
  title: string | null;
  lastMessageAt: string | null;
  archivedAt: string | null;
  createdAt: string;
  /** FTR.NAB.CMN-0002: mail topics. */
  source: "chat" | "email" | "group";
  unreadCount: number;
  writesRequireConfirmation: boolean;
}

/** The letter of a mail message (messages.context.email). */
export interface EmailContext {
  from: string;
  fromName: string;
  to: string[];
  cc: string[];
  subject: string;
  mode: "direct" | "web_only";
  quoted: string;
  tooLarge: string[] | null;
}

export interface MessageContext {
  email?: EmailContext;
  confirmation?: { id: string; status: "approved" | "rejected"; summary: string };
}

/** A call of a tool that waits for the user (tech §3). */
export interface Confirmation {
  id: string;
  conversationId: string;
  server: string;
  tool: string;
  summary: string;
  argsPreview: string;
  status: string;
  createdAt: string;
  expiresAt: string;
}

export interface ToolStep {
  id: string;
  server: string;
  tool: string;
  summary: string;
  status: "running" | "done" | "error";
  /** The tasks of a call of subagents (FTR.NAB.CMN-0009 R8). */
  subagents?: ChatSubagent[];
}

/** The sheets of a spreadsheet in its preview (FTR.NAB.CHAT-0003 tech §6.2): at most 500 rows and 50
 * columns; a formula comes as its text. */
export interface PreviewSheets {
  sheets: {
    name: string;
    rows: number;
    cols: number;
    cells: { v?: string; n?: number; f?: string }[][];
    merges: string[];
    freeze: string;
  }[];
}

export interface Attachment {
  id: string;
  fileName: string;
  mimeType: string;
  size: number;
}

export interface Message {
  id: string;
  conversationId: string;
  /** an event too large for the bus: only ids and status came (FTR.NAB.CMN-0001 tech, decision 23) */
  truncated?: boolean;
  role: "user" | "assistant" | "event" | "notice";
  event?: ChatEventData;
  /** FTR.NAB.CHAT-0002 R2: the service client that wrote a notice and its data for the product. */
  clientName?: string | null;
  payload?: Record<string, unknown> | null;
  /** The skill the user called with the message. */
  skill?: string | null;
  /** The text was recognized from a voice message. */
  voice?: boolean;
  text: string;
  channel: string;
  /** `stopped`: the user stopped the answer (FTR.NAB.CHAT-0004 R9). */
  status: "pending" | "streaming" | "done" | "failed" | "stopped";
  /** A user message waiting in the queue for its answer (FTR.NAB.CHAT-0004 R1). */
  queued?: boolean;
  attachments: Attachment[];
  toolSteps: ToolStep[];
  context?: MessageContext;
  /** FTR.NAB.CMN-0003 tech §3.5: the digest of commitments drawn instead of the text. */
  card?: DigestCard;
  model: string | null;
  errorClass: string | null;
  errorText: string | null;
  replyTo: string | null;
  createdAt: string;
}

export interface MemoryHighlight {
  start: number;
  end: number;
}

export interface Memory {
  id: string;
  text: string;
  source: "agent" | "user";
  pinned: boolean;
  createdAt: string;
  updatedAt: string;
  score?: number | null;
  snippet?: string | null;
  highlights?: MemoryHighlight[];
}

export interface PersonTopic {
  id: string;
  name: string;
  count?: number;
  lastAt: string;
}

export interface PersonSummary {
  id: string;
  name: string;
  primaryEmail?: string;
  lastAt: string;
  topics: PersonTopic[];
}

export interface PeoplePage {
  items: PersonSummary[];
  nextCursor: string | null;
}

export interface PersonReview {
  status: "none" | "pending" | "running" | "ready" | "failed";
  summary?: string | null;
  updatedAt?: string | null;
  error?: string | null;
  canRefresh: boolean;
  refreshBlockedReason?: "comm_disabled" | "model_not_configured" | null;
}

export interface SimilarPerson {
  person: { id: string; name: string; primaryEmail?: string };
  reason: "same_name" | "same_initials" | "same_email" | "same_email_part";
  counts?: { notes: number; topics: number; commitments: number; emails: number };
}

export interface PersonDetail {
  id: string;
  name: string;
  emails: string[];
  lastAt?: string | null;
  topics: PersonTopic[];
  review: PersonReview;
  suggestions: SimilarPerson[];
  counts?: { notes: number; topics: number; commitments: number; emails: number };
}

export interface MergeResult {
  primaryId: string;
  moved: { notes: number; topics: number; commitments: number; emails: number };
}

export interface TaskSchedule {
  kind: "once" | "cron";
  at?: string;
  cron?: string;
  timezone: string;
  human: string;
}

export interface Task {
  id: string;
  title: string;
  instruction: string;
  schedule: TaskSchedule;
  channel: string;
  status: "active" | "paused" | "done" | "cancelled";
  nextRunAt: string | null;
  failures: number;
  pauseReason: string | null;
  lastRun: { at: string; status: string; summary: string | null; error?: string | null } | null;
  createdAt: string;
  /** FTR.NAB.CMN-0003 R14: agent — created in the chat; the rest are prepared memory tasks. */
  kind: "agent" | "memory_collect" | "memory_digest_day" | "memory_digest_week";
  pauseKind: "user" | "source_access" | "budget" | "archived" | null;
  /** the settings of a memory task */
  settings?: { interval?: "15m" | "1h" | "4h" | "1d"; roundTheClock?: boolean };
  /** FTR.NAB.TSK-0001 R1: the model of the task; null — the model of the agent at the moment of a run. */
  model: TaskModel | null;
}

/** The model of a task (FTR.NAB.TSK-0001 R1). */
export interface TaskModel {
  connectionId: string;
  model: string;
  name: string;
  connection: string;
  /** the model is still granted to the user; false — runs go on the model of the agent */
  available: boolean;
}

// ─── FTR.NAB.CMN-0003: the memory of communications (tech §3) ───────
export interface CommTag {
  id: string;
  kind: "person" | "topic";
  label: string;
  email?: string;
  /** the days of communication with the person or on the topic (FTR.NAB.MEM-0001 R20) */
  days?: number;
  notes?: number;
}

export interface CommMessage {
  id: string;
  author: string;
  sentAt: string | null;
  title: string;
  url: string;
  /** a key message of a compacted record (FTR.NAB.MEM-0001 R6) */
  key?: boolean;
}

export interface Commitment {
  id: string;
  text: string;
  /** FTR.NAB.MEM-0002 R4: what the user owes, what is owed to the user, what the chosen subordinates owe */
  direction: "mine" | "theirs" | "subordinate";
  person: CommTag | null;
  topics: CommTag[];
  due: string | null;
  overdue: boolean;
  state: "open" | "done" | "cancelled";
  closedBy: "user" | "agent" | "collector" | null;
  closedAt: string | null;
  /** chat — created by the personal agent in a conversation (FTR.NAB.CMN-0003 R11, tech decision 57);
   * meeting — confirmed from the proposals of a meeting (FTR.NAB.MEM-0003 R5) */
  origin: "collected" | "chat" | "meeting";
  /** null for a commitment from the chat that the collector has not linked to a thread yet */
  noteId: string | null;
  noteTitle: string;
  /** the conversation a commitment from the chat was created in; null when it is gone */
  conversationId: string | null;
  basisUrl: string;
  closeBasisUrl?: string;
}

export interface CommNote {
  id: string;
  title: string;
  excerpt: string;
  source: string;
  /** the item of the source; for a meeting — the id of the recording (FTR.NAB.MEM-0003 R4) */
  itemId: string;
  firstAt: string;
  lastAt: string;
  timePrecision: "minute" | "day";
  messageCount: number;
  people: CommTag[];
  topics: CommTag[];
  openCommitments: number;
  userEdited: boolean;
  /** the level of the record and its period (FTR.NAB.MEM-0001 R1, R17; FTR.NAB.MEM-0003 R4) */
  level: "day" | "week" | "month" | "thread" | "meeting";
  periodFrom: string;
  periodTo: string;
  /** the days of communication of the record */
  days: number;
  /** the thread, the chat or the last message — one link of the record in its source */
  sourceUrl: string;
  /** how many records the compaction merged into this one, and when (null — not compacted) */
  compactedFrom: number | null;
  compactedAt: string | null;
  summary?: string;
  appended?: { at: string; text: string }[];
  messages?: CommMessage[];
  commitments?: Commitment[];
}

export interface CommGraph {
  nodes: { id: string; kind: "person" | "topic"; label: string; notes: number; links: number; days: number }[];
  edges: { a: string; b: string; notes: number; days: number }[];
  totalNodes: number;
  totalEdges: number;
}

export interface CommSource {
  itemId: string;
  source: string;
  title: string;
  connected: boolean;
  enabled: boolean;
}

export interface CommState {
  /** the administrator allows the function now */
  allowed: boolean;
  /** the tabs are shown: allowed, or switched off with something collected to see (R24) */
  available: boolean;
  consentAt: string | null;
  /** the retention in months of the monthly records and the mail threads (FTR.NAB.MEM-0001 R16) */
  retentionMonths: number;
  /** the same retention in days: the version before #42 */
  retentionDays: number;
  /** the last night the compaction of the user worked (FTR.NAB.MEM-0001 R17) */
  compact: { lastAt: string | null };
  semantic: boolean;
  sources: CommSource[];
  /** the block of the collection settings (FTR.NAB.MEM-0002 R3): off or on and how many people are chosen */
  subordinates: { enabled: boolean; count: number };
  /** the recordings of meetings: available now and how many are in the queue (FTR.NAB.MEM-0003 R1, R2) */
  meetings: { enabled: boolean; active: number; queued: number };
  collect: {
    status: "off" | "active" | "paused";
    pauseKind: Task["pauseKind"];
    nextRunAt: string | null;
    backfill: { done: number; total: number } | null;
    budgetUsedPct: number;
  };
  counts: { notes: number; openCommitments: number };
}

export interface CollectSettings {
  sources: { itemId: string; source: string }[];
  interval: "15m" | "1h" | "4h" | "1d";
  roundTheClock: boolean;
  exclusions: { senders: string[]; folders: string[]; chats: string[] };
  /** FTR.NAB.ADM-0001 R8: the muted groups of VK Teams collected all the same. */
  includeMuted?: string[];
  /** FTR.NAB.MEM-0005 R7: collect commitments from communications; off by default. */
  collectCommitments?: boolean;
  /** FTR.NAB.MEM-0002 R3: the people whose promises the collection reports as «subordinates». */
  subordinates: Subordinates;
}

/** The block «Commitments of subordinates»: a switch and up to 20 people with an email. */
export interface Subordinates {
  enabled: boolean;
  people: Subordinate[];
}

export interface Subordinate {
  id: string;
  email: string;
  name?: string;
}

export interface DigestSettings {
  time: string;
  days?: number[];
  weekday?: number;
  channel: string;
}

export interface MemoryTask {
  kind: "collect" | "digest_day" | "digest_week";
  enabled: boolean;
  taskId: string | null;
  status: "off" | "active" | "paused";
  pauseKind: Task["pauseKind"];
  nextRunAt: string | null;
  lastRun: Task["lastRun"];
  settings: CollectSettings & DigestSettings;
}

export interface DigestCard {
  type: "digest";
  period: "day" | "week";
  items: {
    commitmentId: string;
    text: string;
    direction: "mine" | "theirs" | "subordinate";
    group: "overdue" | "due" | "theirs" | "undated" | "subordinate";
    person: CommTag | null;
    topics: CommTag[];
    due: string | null;
    state: string;
    noteId: string;
    url: string;
  }[];
}

export interface CommAdminSettings {
  enabled: boolean;
  /** the retention of the monthly records and the mail threads in months (FTR.NAB.MEM-0001 R16) */
  retentionMonths: number;
  /** the same retention in days: the version before */
  retentionDays: number;
  model: { connectionId: string; model: string } | null;
  /** the model of the compaction; null — the model of the collection (FTR.NAB.MEM-0001 R14, R25) */
  embeddings: { connectionId: string; model: string } | null;
  monthlyLimitUsd: number;
  /** the time of a run of the collector and the threads of a batch set by the administrator; null — the
   * value of the installation in `defaults` (FTR.NAB.CMN-0003 tech, decision 52) */
  runTimeoutMinutes: number | null;
  batchThreads: number | null;
  defaults: { runTimeoutMinutes: number; batchThreads: number };
  /** the boolean switch of the memory; the way belongs to the model connection (FTR.NAB.MEM-0004 R5) */
  thinkingOff: boolean;
  /** the database has the vector extension; the chosen model of embeddings resolves */
  vectorsAvailable: boolean;
  semantic: boolean;
}

/** The records of a user by level (FTR.NAB.MEM-0001 R25; FTR.NAB.MEM-0003 R8). */
export interface CommLevels { day: number; week: number; month: number; thread: number; meeting: number }

/** A month of the memory of communications in the administration (FTR.NAB.MEM-0001 R25, R26, tech §4). */
export interface CommUsage {
  month: string;
  monthlyLimitUsd: number;
  enabledUsers: number;
  activeUsers: number;
  notes: number;
  costUsd: number;
  cost: { collect: number; compact: number; meetings: number };
  /** FTR.NAB.MEM-0003 R8: the recordings of meetings of the month, numbers only */
  meetings: { count: number; minutes: number; costUsd: number; failed: number };
  compaction: {
    charsIn: number;
    charsOut: number;
    /** characters in to characters out, one decimal; null until the first compaction */
    ratio: number | null;
    ok: number;
    failed: number;
    lastNightAt: string | null;
    brokenUsers: number;
  };
  levels: CommLevels;
  commitments: { open: number; closedInMonth: number; overdue: number };
  collect: {
    outcomes: { ok: number; busy: number; rate_limited: number; source_access: number; timeout: number; error: number };
    messagesBySource: { itemId: string; source: string; title: string; messages: number }[];
  };
  items: CommUsageRow[];
}

export interface CommUsageRow {
  userId: string;
  email: string;
  notes: number;
  levels: CommLevels;
  runs: number;
  lastCollect: { at: string; outcome: string } | null;
  costUsd: number;
  costCollect: number;
  costCompact: number;
  limitUsedPct: number;
  lastCompactAt: string | null;
  compactBroken: boolean;
  openCommitments: number;
  /** FTR.NAB.MEM-0003 R8: the recordings of meetings of the user and their minutes */
  meetings: number;
  meetingMinutes: number;
}

/** A day of the charts of the usage (FTR.NAB.MEM-0001 R26; FTR.NAB.MEM-0003 R8). */
export interface CommUsageDay {
  day: string;
  costCollect: number;
  costCompact: number;
  messages: number;
  created: number;
  levels: CommLevels;
  meetings: { records: number; minutes: number };
}

/** A recording of a meeting (FTR.NAB.MEM-0003 tech §3). */
export interface Meeting {
  id: string;
  title: string;
  status: "queued" | "transcribing" | "summarizing" | "ready" | "failed" | "cancelled";
  position: number;
  meetingAt: string;
  queuedAt: string;
  startedAt?: string;
  finishedAt?: string;
  durationSeconds: number;
  language: string;
  audioSize: number;
  audioMime: string;
  engine?: string;
  model?: string;
  errorClass?: string;
  noteId?: string | null;
  proposals: MeetingProposal[];
  costUsd: number;
  createdAt: string;
}

/** A commitment the model found in a meeting; saved only after the user confirms it (FTR.NAB.MEM-0003 R5). */
export interface MeetingProposal {
  index: number;
  text: string;
  owe: "mine" | "person";
  personName?: string;
  personEmail?: string | null;
  /** the person is among the chosen subordinates: the server saves the direction itself */
  subordinate?: boolean;
  due?: string | null;
  /** the second of the recording */
  at?: number;
  saved: boolean;
  skipped: boolean;
}

/** One confirmed proposal of a meeting (FTR.NAB.MEM-0003 tech §3). */
export interface MeetingCommitmentItem {
  proposalIndex: number;
  text: string;
  owe: "mine" | "person";
  personId?: string;
  personName?: string;
  due?: string;
}

export interface TaskRun {
  id: string;
  startedAt: string;
  finishedAt: string | null;
  status: "running" | "succeeded" | "failed";
  summary: string | null;
  messageId: string | null;
  errorClass: string | null;
  errorText: string | null;
  /** channel_unavailable: the result went to the web (R5). */
  deliveryNote: string | null;
  /** FTR.NAB.TSK-0001 R1: the model the run was executed on. */
  model: string | null;
  /** model_unavailable: the task asked for a model that was gone, the run went on the default one. */
  modelNote?: "model_unavailable" | null;
  /** FTR.NAB.CMN-0001 R37: the run was started by «Run now» without changing the schedule. */
  manual?: boolean;
  /** FTR.NAB.CMN-0001 R37: false — the run called task_result with notify=false and sent no message. */
  notify?: boolean;
  /** Full result recorded by task_result. */
  result?: string | null;
}

export interface SpaceInfo {
  state: "running" | "sleeping" | "starting" | "stopping";
  usedBytes: number;
  quotaBytes: number;
  files: number;
  lastActivityAt: string | null;
  enabled: boolean;
  /** FTR.NAB.SPC-0001: the totals of the four sections and their TTL. */
  sections?: Record<"output" | "context" | "skills" | "other", { bytes: number; files: number }>;
  retention?: { piOutputDays: number; otherFileDays: number; bundleDays: number };
}

export interface SpaceEntry {
  name: string;
  path: string;
  isDir: boolean;
  size: number;
  files: number;
  readOnly: boolean;
  modifiedAt?: string;
  modifiedBy?: "agent" | "user" | "system";
}

export interface SpaceTree {
  items: SpaceEntry[];
  totalBytes: number;
  totalFiles: number;
}

export interface OwnSkill {
  name: string;
  description: string;
  valid: boolean;
  files?: string[];
}

export interface SpaceFile {
  path: string;
  size: number;
  sha256: string;
  modifiedAt: string;
  modifiedBy: "agent" | "user" | "system";
}

export interface ContextLink {
  name: string;
  required: boolean;
  purpose?: string;
}

/** The context of a team (FTR.NAB.CMN-0011): the paths inside its repository, the
 *  exclusions, the declared connections and what the last synchronization measured. */
export interface ContextMeta {
  skillsPath: string;
  instructionsPath: string;
  exclude: string[];
  sizeBytes?: number;
  files?: number;
  connections?: ContextLink[];
}

export interface CatalogItem {
  id: string;
  type: "mcp" | "skill" | "context";
  name: string;
  title: string;
  description: string;
  mode: "personal" | "platform" | null;
  authKind?: string;
  readOnly: boolean;
  status: "available" | "unavailable";
  connected: boolean;
  connectedAt: string | null;
  /** When the personal access expires (FTR.NAB.CMN-0001 R11); null — no live expiry. */
  expiresAt: string | null;
  /** The personal access state; none is shared or disconnected access (R11). */
  accessState: "none" | "valid" | "no_expiry" | "expired" | "reconnect";
  /** The server refused the personal access: the user connects the item again (R11). */
  needsReconnect: boolean;
  /** The last successful synchronization of a context (FTR.NAB.CMN-0011 R11). */
  syncedAt?: string | null;
  /** The required connections of a context the user has not connected (R8). */
  missingConnections?: ContextLink[];
  /** How many skills a context brings (FTR.NAB.CMN-0011 R7). */
  skillCount?: number;
}


// ─── administration ─────────────────────────────────────────────────

/** A group of a user in the list of Administration → Users (FTR.NAB.CMN-0007 R7): the built-in groups come without a
 *  membership of their own — «all» belongs to everyone, «admins» follows the role. */
export interface UserGroupRef {
  id: string;
  name: string;
  builtin: "all" | "admins" | null;
}

export interface AdminUser {
  id: string;
  email: string;
  name: string;
  isAdmin: boolean;
  status: "invited" | "active" | "blocked" | "archived";
  lastSeenAt: string | null;
  createdAt: string;
  channels: string[];
  /** The memberships of the user (FTR.NAB.CMN-0007 R7). */
  groups: UserGroupRef[];
  archivedAt?: string;
  archivedBy?: string;
  purgeAfter?: string;
}

/** A channel of the instance (tech §2.1). */
export interface AdminChannel {
  /** web, email, vkteams, telegram or the name of a product (a service client). */
  kind: string;
  enabled: boolean;
  allUsers: boolean;
  groupsEnabled: boolean;
  usersCount: number;
  status: string;
  statusReason: string | null;
  statusAt: string | null;
  settings: Record<string, unknown>;
  secrets: string[];
  locked?: boolean;
  product?: boolean;
}

export interface EmailSettings {
  provider: "google" | "yandex360" | "vkworkmail";
  mailbox: string;
  aliases: string[];
  domains: string[];
  authservId: string;
  imap: { host: string; port: number };
  smtp: { host: string; port: number };
}

export interface EmailLogEntry {
  id: number;
  at: string;
  from: string;
  subject: string;
  result: "accepted" | "rejected" | "ignored" | "unavailable";
  reason: string | null;
}

export interface UserChannel {
  kind: string;
  available: boolean;
  reason: "always" | "all_users" | "user" | "disabled";
  binding?: { account: string; boundAt: string };
}

/** A turn waiting for the pod of the agent (FTR.NAB.CMN-0004 tech §2). */
export interface AgentWait {
  conversationId: string;
  messageId: string;
  state: "starting" | "queued";
  position?: number;
}

/** GET /admin/api/v1/agent-pods (FTR.NAB.CMN-0004 tech §5). */
export interface AgentPod {
  ownerId: string;
  ownerKind: "user" | "group";
  title: string;
  channel?: string;
  state: "starting" | "ready" | "stopping";
  stopReason?: string;
  warm: boolean;
  busy: boolean;
  sessions: number;
  startedAt: string;
  lastActivityAt: string;
  node?: string;
  image: string;
}
export interface AgentPods {
  enabled: boolean;
  capacity: { max: number | null; source: "config" | "quota" | "cluster" | "none"; used: number; starting: number;
    learnedAt: string | null; probeAfter: string | null };
  warm: { now: number; target: number | null };
  queue: { length: number; oldestSeconds: number };
  pods: AgentPod[];
}

export interface GroupAgent {
  id: string;
  channel: string;
  chatId: string;
  chatTitle: string;
  membersCount: number | null;
  owner: { id: string; email: string; name: string } | null;
  name: string;
  tone: Tone;
  connectionId: string | null;
  model: string | null;
  skills: string[];
  status: "active" | "disabled" | "removed";
  dataUntil: string | null;
  costMonth: number;
  createdAt: string;
}

export interface UserCard {
  user: AdminUser;
  channels: UserChannel[];
  groupAgents: GroupAgent[];
}

export interface RestoreRequest {
  id: string;
  userId: string;
  email: string;
  name: string;
  archivedAt: string | null;
  requestedAt: string;
  newIdentity: { issuer: string; subject: string } | null;
}

export interface ArchiveResult {
  email: string;
  result: "archived" | "restored" | "already_archived" | "already_active" | "not_found" | "purged";
}

export interface ModelDef {
  id: string;
  name?: string;
  contextWindow: number;
  maxTokens: number;
  reasoning: boolean;
  input?: string[];
  thinkingLevelMap?: Record<string, string | null>;
  cost?: { input: number; output: number; cacheRead: number; cacheWrite: number };
  /** FTR.NAB.CHAT-0001 R8: the model calls tools; it only answers /embeddings; other ids. */
  tools?: boolean;
  embeddings?: boolean;
  /** Optional codemode mode of the model: administrator's manual setting. */
  codemode?: boolean;
  aliases?: string[];
  /** R7: where each capability came from; the fields an administrator set; the provider no longer lists it. */
  sources?: Record<string, "provider" | "catalog" | "probe" | "manual" | "default">;
  overrides?: string[];
  gone?: boolean;
}

/** An edit of the capabilities of a model (R8). */
export interface CapsPatch {
  image?: boolean;
  tools?: boolean;
  reasoning?: boolean;
  codemode?: boolean;
  contextWindow?: number;
  maxTokens?: number;
  cost?: { input: number; output: number; cacheRead: number; cacheWrite: number };
  reset?: string[];
}

export type ModelRef = { id: string; overrides?: CapsPatch };

export type ConnectionType = "deepseek" | "gigachat" | "zai" | "openai_compatible";

/** GET /admin/api/v1/model-connections: the connections and the presets of the types. */
export interface ModelConnectionList {
  items: ModelConnection[];
  types: { type: ConnectionType; baseUrl?: string; models?: ModelDef[]; scopes?: string[]; defaultScope?: string; endpoints?: Record<string, string> }[];
}

export interface ModelConnection {
  id: string;
  name: string;
  type: ConnectionType;
  baseUrl: string;
  options: Record<string, string>;
  models: ModelDef[];
  /** R10: models the provider lists and the connection does not have. */
  discovered: { id: string; name: string; firstSeenAt: string }[];
  newCount: number;
  keyLast4: string;
  enabled: boolean;
  status: string;
  statusReason: string | null;
  checkedAt: string | null;
  refreshedAt: string | null;
  createdAt: string;
  /** how an OpenAI-compatible connection switches thinking off (FTR.NAB.MEM-0004 R5) */
  thinkingOffMethod?: "chat-template" | "reasoning-effort" | null;
}

export interface Choice {
  connectionId: string;
  model: string;
  thinking?: string;
}

export interface PersonalModels {
  default: Choice | null;
  available: Choice[];
}

export interface CheckResult {
  results: { model: string; ok: boolean; latencyMs?: number; errorClass?: string; httpStatus?: number; message?: string; embeddings?: boolean;
    /** R9: the probes of images and tools. */
    caps?: Record<string, "confirmed" | "unconfirmed" | "skipped"> }[];
}

export interface Harness {
  name: string;
  version: string;
  status: string;
}

/** A tool of an MCP item as its check reported it (FTR.NAB.CMN-0006 tech §3.2). */
export interface CatalogTool {
  name: string;
  description?: string;
  readOnly: boolean;
  destructive?: boolean;
  /** String arguments: the ones that can be files of the space. */
  stringArgs?: string[];
  /** Arguments that are lists of strings: lists of files of the space (FTR.NAB.CHAT-0003 R12). */
  stringListArgs?: string[];
}

/** A string argument of a tool that is a path in the user's space (R14). */
export interface FileArg {
  tool: string;
  arg: string;
}

export interface AdminCatalogItem {
  id: string;
  type: "mcp" | "skill" | "context";
  name: string;
  title: string;
  description: string;
  source: { kind: string; url?: string; repo?: string; path?: string; ref?: string };
  mode: "personal" | "platform" | null;
  personalAuth: { kind: string; authorizeUrl?: string; tokenUrl?: string; clientId?: string; scopes?: string[]; audience?: string; hasSecret?: boolean;
    /** FTR.NAB.ADM-0001 tech §3.1: what the discovery of OAuth MCP found, and why it failed. */
    issuer?: string; resource?: string; registeredAt?: string; error?: { code: string; detail: string } } | null;
  platformAuth: Record<string, string>;
  readOnly: boolean;
  exposure: string;
  published: boolean;
  status: string | null;
  statusReason: string | null;
  tools: CatalogTool[];
  /** FTR.NAB.CMN-0006 R13, R14: null — the old rule of readOnly. */
  allowedTools: string[] | null;
  fileArgs: FileArg[];
  fileMaxBytes: number;
  /** FTR.NAB.CHAT-0003 R10, R11, R25: result paths, their limit, the tools that write only to the space. */
  resultArgs?: FileArg[];
  resultMaxBytes?: number;
  spaceOnlyTools?: string[];
  newTools?: string[];
  /** The last successful check. */
  checkedAt: string | null;
  skills: string[];
  /** FTR.NAB.CMN-0011: the paths, the exclusions, the declared connections, the sizes. */
  context?: ContextMeta;
  syncedAt: string | null;
  callbackUrl?: string;
  hookUrl?: string;
  hookSecret?: string;
}

export interface ServiceAgent {
  name: string;
  description: string;
  harness: string;
  model: Choice;
  instructions: string;
  skills: string[];
  mcp: string[];
  acceptCallerMcp: boolean;
  /** FTR.HMR.CMN-0007 R12: the workspace of the caller is gone. */
  workspace: "none" | "nabu";
  /** FTR.NAB.CMN-0008 R6: the sandbox profile of a workspace in Nabu; absent — the default of the stand. */
  workspaceProfile?: string;
  /** FTR.HMR.CMN-0007 R17: the proxies of the sandbox of a run. */
  proxies?: string[];
  limits: { timeoutSec: number; maxTokens: number };
  clients: string[];
  enabled: boolean;
  runsWeek: number;
  failedWeek: number;
  updatedAt: string;
}

export interface Run {
  id: string;
  agent: string;
  clientName: string;
  initiator: string | null;
  status: string;
  summary: string | null;
  errorClass: string | null;
  errorText: string | null;
  startedAt: string;
  finishedAt: string | null;
  /** FTR.HMR.CMN-0007 R20, tech §2.3. */
  proxies?: string[];
  files?: { files: number; bytes: number } | null;
  changes?: { files: number } | null;
  /** FTR.HMR.CMN-0008 R10; FTR.NAB.CMN-0010 R6. */
  check?: { status: string; attempts: number; maxAttempts: number } | null;
  stopReason?: string | null;
}

export interface ServiceClient {
  id: string;
  name: string;
  url: string;
  clientId: string;
  agents: string[];
  canDelegate: boolean;
  canImport: boolean;
  canArchive: boolean;
  canRestore: boolean;
  enabled: boolean;
  prevSecretExpiresAt: string | null;
  createdAt: string;
  secret?: string;
}

export interface UsageGroup {
  key: string;
  label: string;
  tokensIn: number;
  tokensOut: number;
  cacheRead: number;
  cacheWrite: number;
  costUsd: number;
  requests: number;
}

export interface AuditEntry {
  id: number;
  at: string;
  agentKind: "personal" | "service" | "plugin";
  agent: string;
  userEmail: string | null;
  clientName: string | null;
  initiatorEmail: string | null;
  channel: string;
  server: string | null;
  tool: string;
  argsSummary: string | null;
  result: "ok" | "error";
  error: string | null;
}

// ─── FTR.NAB.CMN-0007: groups of users and access ───────────────────

export interface GroupGrants {
  models: Choice[];
  defaultModel: Choice | null;
  channels: string[];
  catalogItems: string[];
  plugins?: string[];
}

export interface UserGroup {
  id: string;
  name: string;
  description: string | null;
  builtin: "all" | "admins" | null;
  position: number;
  memberCount: number;
  /** null for «admins»: it has everything enabled. */
  grants: GroupGrants | null;
  allEnabled: boolean;
}

export interface GroupMember {
  id: string;
  email: string;
  name: string;
}

export interface EffectiveAccess {
  admin: boolean;
  groups: { id: string; name: string; builtin: "all" | "admins" | null }[];
  models: { connectionId: string; model: string; name: string; connection: string; via: string[] }[];
  defaultModel: { connectionId: string; model: string; source: "user" | "group" | "global" | "first"; groupId?: string } | null;
  channels: { kind: string; via: string[] }[];
  catalogItems: { id: string; type: "mcp" | "skill" | "context"; title: string; mode: string | null; via: string[] }[];
}

// ─── FTR.NAB.CMN-0008: sandbox profiles and library requests ─────────

export interface SandboxPackage { name: string; version?: string }
export interface SandboxManifest {
  name: string;
  kind: "builtin" | "custom";
  version?: string;
  digest?: string;
  tools?: { group: string; name: string; version?: string }[];
  python?: SandboxPackage[];
  system?: SandboxPackage[];
  commands?: string[];
  includes?: string;
  description?: string;
}
export interface SandboxProfile {
  name: string;
  kind: "builtin" | "custom";
  imageRef: string;
  imageDigest?: string;
  pendingRef?: string;
  description: string;
  state: "checking" | "ready" | "error";
  error?: string;
  baseVersion?: string;
  nodesReady: number;
  nodesTotal: number;
  assignedTo: { personal: boolean; group: boolean; services: string[] };
  inventory?: SandboxManifest;
  checkedAt?: string;
}
export interface SandboxProfiles {
  customImages: boolean;
  prefixes: string[];
  currentVersion: string;
  profiles: SandboxProfile[];
  assignments: { personal: string; group: string; defaults: Record<string, string>;
    /** FTR.HMR.CMN-0007 R24: the proxies of personal and group sandboxes. */
    proxies?: { personal: string[]; group: string[] } };
}

/** FTR.HMR.CMN-0007 R16, tech §3.1: a proxy of sandboxes. */
export interface ProxyHost { host: string; port: number; internal: boolean }
export interface ProxyEnv { name: string; value?: string; secret: boolean; set?: boolean }
export interface ProxyRegistry { ecosystem: string; url: string; internal: boolean; token?: string; tokenSet?: boolean }
export interface SandboxProxy {
  name: string;
  kind: "packages" | "hosts";
  title: string;
  description: string;
  ecosystems?: string[];
  registries?: ProxyRegistry[];
  allow: ProxyHost[];
  env: ProxyEnv[];
  state: "checking" | "ok" | "unreachable";
  checkError?: string;
  checkedAt?: string;
  assigned?: { personal: boolean; group: boolean; services: string[] };
}
export type ProxyTemplates = { packages: Record<string, { hosts: string[]; env: string[] }> };
export type PackageEcosystem = "pypi" | "apt" | "binary" | "python-module" | "command";
export type PackageStatus = "new" | "planned" | "added" | "rejected";
export interface PackageRow {
  ecosystem: PackageEcosystem;
  name: string;
  aliases: { ecosystem: string; name: string; builtin: boolean }[];
  users: number;
  signals: number;
  bySource: { agent?: number; auto?: number };
  byProfile: Record<string, number>;
  byKind: { personal?: number; group?: number; service?: number };
  previousSignals: number;
  new: boolean;
  lastAt: string;
  status: PackageStatus;
  profile?: string;
  version?: string;
  note?: string;
  lookalike?: string;
}
export interface PackageCard extends PackageRow {
  reasons: { text: string; profile: string; at: string }[];
  daily: { day: string; signals: number }[];
  history: { status: PackageStatus; profile?: string; version?: string; note?: string; by?: string; at: string }[];
}

export type GlobalRole = "admin" | "member";
export type AgentProvider = "claude" | "copilot" | "antigravity";
export type ItemType = "feature" | "story" | "task" | "bug";
export type ItemStatus = "start" | "in_progress" | "done";
export type ItemPriority = "low" | "medium" | "high" | "critical";
export type SprintStatus = "planned" | "active" | "completed";
export type RunStatus =
  | "starting"
  | "running"
  | "paused"
  | "completed"
  | "needs_attention"
  | "failed"
  | "stopped";

export interface LoginProvider {
  name: string;
  hint?: string;
  icon?: string;
}

export interface TeamRepo {
  alias: string;
  url: string;
  defaultBase?: string;
  allowedTools?: string[];
  model?: string;
}

export interface Team {
  id: string;
  name: string;
  description?: string;
  oidcGroups?: string[];
  repos: TeamRepo[];
  webhookUrl?: string;
  webhookFormat?: string;
  defaultModel?: string;
  models?: Record<string, string>;
  aiDisabled?: boolean;
  skillsRepo?: string;
  skillsBranch?: string;
  nextItemSeq: number;
  createdAt: string;
  updatedAt: string;
}

export interface TeamMember {
  teamId: string;
  memberKey: string;
  userSub?: string;
  pendingIdentifier?: string;
  userName?: string;
  userEmail?: string;
  teamRole: "lead" | "member";
  source: string;
  addedAt: string;
}

export interface Me {
  subject: string;
  name: string;
  email: string;
  role: GlobalRole;
  hasClaudeToken: boolean;
  hasGHToken: boolean;
  hasCopilotToken: boolean;
  hasAntigravityToken: boolean;
  defaultAgent: AgentProvider;
  defaultModel: string;
  gitName: string;
  gitEmail: string;
  sessionLimit: number;
  weekLimit: number;
  teams: Team[];
}

export interface AdminUser {
  subject: string;
  name: string;
  email: string;
  preferredUsername: string;
  role: GlobalRole;
  hasClaudeToken: boolean;
  hasGHToken: boolean;
  hasCopilotToken: boolean;
  hasAntigravityToken: boolean;
  teamIds: string[];
  lastSeenAt: string;
}

export interface Sprint {
  id: string;
  teamId: string;
  name: string;
  goal?: string;
  startDate?: string;
  endDate?: string;
  status: SprintStatus;
  createdAt: string;
}

export interface WorkItemNote {
  id: string;
  author: string;
  text: string;
  createdAt: string;
}

export interface WorkItemHistoryEntry {
  id: string;
  actor: string;
  action: string;
  detail: string;
  createdAt: string;
}

export interface WorkItem {
  teamId: string;
  number: number;
  type: ItemType;
  parentNumber?: number;
  sprintId?: string;
  title: string;
  description?: string;
  acceptanceCriteria?: string;
  status: ItemStatus;
  priority: ItemPriority;
  position: number;
  repos?: string[];
  labels?: string[];
  blockedBy?: number[];
  keepOpen?: boolean;
  assigneeSub?: string;
  assigneeName?: string;
  queuedForAuto?: boolean;
  queuedBySub?: string;
  queuedByName?: string;
  queuedAt?: string;
  activeRunId?: string;
  branch?: string;
  prLinks?: string[];
  notes?: WorkItemNote[];
  history?: WorkItemHistoryEntry[];
  createdBySub?: string;
  createdAt: string;
  updatedAt: string;
}

export interface Run {
  runId: string;
  teamId: string;
  itemNumber: number;
  itemTitle: string;
  userSub: string;
  userName: string;
  trigger: string;
  agent?: AgentProvider;
  model?: string;
  status: RunStatus;
  runtimeRef?: string;
  branch?: string;
  repos?: string[];
  sessionId?: string;
  resumeAfter?: number;
  attempts: number;
  summary?: string;
  errorLog?: string;
  prLinks?: string[];
  startedAt: string;
  finishedAt?: string;
}

export interface ActivityEvent {
  seq: number;
  timestamp: string;
  kind: "status" | "assistant" | "tool" | "subagent" | "rate_limit" | "result" | "error";
  message: string;
}

export interface UsageWindow {
  name: string;
  used: number;
  reset: string;
}

export interface UsageSnapshot {
  source: string;
  checkedAt: string;
  windows: UsageWindow[];
}

export interface CredentialsView {
  hasClaudeToken: boolean;
  hasGHToken: boolean;
  hasCopilotToken: boolean;
  hasAntigravityToken: boolean;
  defaultAgent: AgentProvider;
  defaultModel: string;
  gitName: string;
  gitEmail: string;
  sessionLimit: number;
  weekLimit: number;
  lastUsage?: UsageSnapshot;
}

export interface APIKey {
  id: string;
  userSub: string;
  name: string;
  prefix: string;
  createdAt: string;
  lastUsedAt?: string;
  revoked: boolean;
}

export type WhiteboardElementKind = "note" | "group";
export type WhiteboardColor = "amber" | "blue" | "green" | "purple" | "rose" | "slate";

export interface Whiteboard {
  id: string;
  teamId: string;
  name: string;
  description?: string;
  createdBySub?: string;
  createdByName?: string;
  createdAt: string;
  updatedAt: string;
}

export interface WhiteboardElement {
  id: string;
  teamId: string;
  boardId: string;
  kind: WhiteboardElementKind;
  groupId?: string;
  title: string;
  body?: string;
  color: WhiteboardColor;
  x: number;
  y: number;
  w: number;
  h: number;
  zIndex: number;
  order?: number;
  collapsed?: boolean;
  linkedItemNumber?: number;
  linkedItemType?: ItemType;
  createdBySub?: string;
  createdByName?: string;
  createdAt: string;
  updatedAt: string;
}

export interface WhiteboardElementPatch {
  id: string;
  title?: string;
  body?: string;
  color?: WhiteboardColor;
  groupId?: string;
  x?: number;
  y?: number;
  w?: number;
  h?: number;
  zIndex?: number;
  order?: number;
  collapsed?: boolean;
}

export interface ConvertWhiteboardItemSpec {
  sourceElementId?: string;
  type: ItemType;
  parentNumber?: number;
  sprintId?: string;
  title: string;
  description?: string;
  acceptanceCriteria?: string;
  priority: ItemPriority;
  keepOpen?: boolean;
  repos?: string[];
  labels?: string[];
}

export interface ConvertWhiteboardRequest {
  existingParentNumber?: number;
  parent?: ConvertWhiteboardItemSpec;
  children?: ConvertWhiteboardItemSpec[];
}

export interface ConvertWhiteboardResponse {
  created: WorkItem[];
  updatedElements: WhiteboardElement[];
}

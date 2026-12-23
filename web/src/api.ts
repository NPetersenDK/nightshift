import type {
  APIKey,
  ActivityEvent,
  AdminUser,
  AgentProvider,
  ConvertWhiteboardRequest,
  ConvertWhiteboardResponse,
  CredentialsView,
  LoginProvider,
  Me,
  Run,
  Sprint,
  Team,
  TeamMember,
  UsageSnapshot,
  Whiteboard,
  WhiteboardElement,
  WhiteboardElementPatch,
  WorkItem,
} from "./types";

async function req<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", ...(init?.headers ?? {}) },
    ...init,
  });
  if (!res.ok) {
    let msg = `${res.status} ${res.statusText}`;
    try {
      const body = await res.json();
      if (body?.error) msg = body.error;
    } catch {
      // ignore non-json error bodies
    }
    throw new Error(msg);
  }
  return res.json() as Promise<T>;
}

export const api = {
  version: () => req<{ version: string }>("/version"),
  me: () => req<Me>("/auth/me"),
  loginProviders: () => req<LoginProvider[]>("/auth/providers"),
  oidcLoginUrl: (hint?: string) =>
    hint ? `/auth/oidc/login?hint=${encodeURIComponent(hint)}` : "/auth/oidc/login",

  // Teams & admin
  listTeams: () => req<Team[]>("/api/teams"),
  createTeam: (body: Partial<Team> & { name: string }) =>
    req<Team>("/api/teams", { method: "POST", body: JSON.stringify(body) }),
  updateTeam: (teamId: string, body: Partial<Team>) =>
    req<Team>(`/api/teams/${encodeURIComponent(teamId)}`, { method: "PUT", body: JSON.stringify(body) }),
  deleteTeam: (teamId: string) =>
    req<{ status: string }>(`/api/teams/${encodeURIComponent(teamId)}`, { method: "DELETE" }),
  testWebhook: (teamId: string) =>
    req<{ status: string }>(`/api/teams/${encodeURIComponent(teamId)}/webhook/test`, { method: "POST" }),
  listMembers: (teamId: string) =>
    req<TeamMember[]>(`/api/teams/${encodeURIComponent(teamId)}/members`),
  addMember: (teamId: string, body: { userSub?: string; identifier?: string; teamRole: "lead" | "member" }) =>
    req<TeamMember>(`/api/teams/${encodeURIComponent(teamId)}/members`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
  updateMemberRole: (teamId: string, memberKey: string, teamRole: "lead" | "member") =>
    req<TeamMember>(`/api/teams/${encodeURIComponent(teamId)}/members/${encodeURIComponent(memberKey)}`, {
      method: "PATCH",
      body: JSON.stringify({ teamRole }),
    }),
  removeMember: (teamId: string, memberKey: string) =>
    req<{ status: string }>(`/api/teams/${encodeURIComponent(teamId)}/members/${encodeURIComponent(memberKey)}`, {
      method: "DELETE",
    }),
  adminListUsers: () => req<AdminUser[]>("/api/admin/users"),

  // Sprints
  listSprints: (teamId: string) =>
    req<Sprint[]>(`/api/teams/${encodeURIComponent(teamId)}/sprints`),
  createSprint: (teamId: string, body: Partial<Sprint> & { name: string }) =>
    req<Sprint>(`/api/teams/${encodeURIComponent(teamId)}/sprints`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
  updateSprint: (teamId: string, sprintId: string, body: Partial<Sprint>) =>
    req<Sprint>(`/api/teams/${encodeURIComponent(teamId)}/sprints/${encodeURIComponent(sprintId)}`, {
      method: "PATCH",
      body: JSON.stringify(body),
    }),
  deleteSprint: (teamId: string, sprintId: string) =>
    req<{ status: string }>(`/api/teams/${encodeURIComponent(teamId)}/sprints/${encodeURIComponent(sprintId)}`, {
      method: "DELETE",
    }),

  // Work items
  listItems: (teamId: string) =>
    req<WorkItem[]>(`/api/teams/${encodeURIComponent(teamId)}/items`),
  createItem: (teamId: string, body: Partial<WorkItem> & { title: string }) =>
    req<WorkItem>(`/api/teams/${encodeURIComponent(teamId)}/items`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
  updateItem: (teamId: string, num: number, body: Partial<WorkItem>) =>
    req<WorkItem>(`/api/teams/${encodeURIComponent(teamId)}/items/${num}`, {
      method: "PATCH",
      body: JSON.stringify(body),
    }),
  deleteItem: (teamId: string, num: number) =>
    req<{ status: string }>(`/api/teams/${encodeURIComponent(teamId)}/items/${num}`, {
      method: "DELETE",
    }),
  addNote: (teamId: string, num: number, text: string) =>
    req<WorkItem>(`/api/teams/${encodeURIComponent(teamId)}/items/${num}/notes`, {
      method: "POST",
      body: JSON.stringify({ text }),
    }),

  // Whiteboards
  listWhiteboards: (teamId: string) =>
    req<Whiteboard[]>(`/api/teams/${encodeURIComponent(teamId)}/whiteboards`),
  createWhiteboard: (teamId: string, body: { name: string; description?: string }) =>
    req<Whiteboard>(`/api/teams/${encodeURIComponent(teamId)}/whiteboards`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
  updateWhiteboard: (teamId: string, boardId: string, body: { name?: string; description?: string }) =>
    req<Whiteboard>(`/api/teams/${encodeURIComponent(teamId)}/whiteboards/${encodeURIComponent(boardId)}`, {
      method: "PATCH",
      body: JSON.stringify(body),
    }),
  deleteWhiteboard: (teamId: string, boardId: string) =>
    req<{ status: string }>(`/api/teams/${encodeURIComponent(teamId)}/whiteboards/${encodeURIComponent(boardId)}`, {
      method: "DELETE",
    }),
  listWhiteboardElements: (teamId: string, boardId: string) =>
    req<WhiteboardElement[]>(
      `/api/teams/${encodeURIComponent(teamId)}/whiteboards/${encodeURIComponent(boardId)}/elements`
    ),
  createWhiteboardElement: (
    teamId: string,
    boardId: string,
    body: Partial<WhiteboardElement> & { kind: WhiteboardElement["kind"] }
  ) =>
    req<WhiteboardElement>(
      `/api/teams/${encodeURIComponent(teamId)}/whiteboards/${encodeURIComponent(boardId)}/elements`,
      {
        method: "POST",
        body: JSON.stringify(body),
      }
    ),
  updateWhiteboardElement: (
    teamId: string,
    boardId: string,
    elemId: string,
    body: Omit<WhiteboardElementPatch, "id">
  ) =>
    req<WhiteboardElement>(
      `/api/teams/${encodeURIComponent(teamId)}/whiteboards/${encodeURIComponent(boardId)}/elements/${encodeURIComponent(elemId)}`,
      {
        method: "PATCH",
        body: JSON.stringify(body),
      }
    ),
  batchUpdateWhiteboardElements: (teamId: string, boardId: string, elements: WhiteboardElementPatch[]) =>
    req<WhiteboardElement[]>(
      `/api/teams/${encodeURIComponent(teamId)}/whiteboards/${encodeURIComponent(boardId)}/elements`,
      {
        method: "PATCH",
        body: JSON.stringify({ elements }),
      }
    ),
  deleteWhiteboardElement: (teamId: string, boardId: string, elemId: string, deleteChildren = false) =>
    req<{ status: string }>(
      `/api/teams/${encodeURIComponent(teamId)}/whiteboards/${encodeURIComponent(boardId)}/elements/${encodeURIComponent(elemId)}${deleteChildren ? "?deleteChildren=true" : ""}`,
      { method: "DELETE" }
    ),
  convertWhiteboard: (teamId: string, boardId: string, body: ConvertWhiteboardRequest) =>
    req<ConvertWhiteboardResponse>(
      `/api/teams/${encodeURIComponent(teamId)}/whiteboards/${encodeURIComponent(boardId)}/convert`,
      {
        method: "POST",
        body: JSON.stringify(body),
      }
    ),

  // Runs
  getItemPrompt: (teamId: string, num: number) =>
    req<{ branch: string; repos: string[]; prompt: string }>(
      `/api/teams/${encodeURIComponent(teamId)}/items/${num}/prompt`
    ),
  startItem: (teamId: string, num: number, opts?: { agent?: AgentProvider; model?: string }) =>
    req<Run>(`/api/teams/${encodeURIComponent(teamId)}/items/${num}/start`, {
      method: "POST",
      body: JSON.stringify(opts ?? {}),
    }),
  queueItem: (teamId: string, num: number, queued: boolean) =>
    req<WorkItem>(`/api/teams/${encodeURIComponent(teamId)}/items/${num}/queue`, {
      method: "POST",
      body: JSON.stringify({ queued }),
    }),
  listRuns: (teamId?: string) =>
    req<Run[]>(teamId ? `/api/runs?teamId=${encodeURIComponent(teamId)}` : "/api/runs"),
  getRun: (runId: string) =>
    req<{ run: Run; activity: ActivityEvent[] }>(`/api/runs/${encodeURIComponent(runId)}`),
  stopRun: (runId: string) =>
    req<Run>(`/api/runs/${encodeURIComponent(runId)}/stop`, { method: "POST" }),

  // Personal credentials, usage & API keys
  getCredentials: () => req<CredentialsView>("/api/me/credentials"),
  updateCredentials: (body: {
    claudeToken?: string;
    ghToken?: string;
    copilotToken?: string;
    antigravityToken?: string;
    defaultAgent?: AgentProvider;
    defaultModel?: string;
    gitName?: string;
    gitEmail?: string;
    sessionLimit?: number;
    weekLimit?: number;
  }) => req<CredentialsView>("/api/me/credentials", { method: "PUT", body: JSON.stringify(body) }),
  deleteCredential: (kind: "claude" | "github" | "copilot" | "antigravity") =>
    req<CredentialsView>(`/api/me/credentials/${kind}`, {
      method: "DELETE",
    }),
  getUsage: () =>
    req<{ usage?: UsageSnapshot; sessionLimit: number; weekLimit: number }>("/api/me/usage"),
  refreshUsage: () => req<UsageSnapshot>("/api/me/usage/refresh", { method: "POST" }),
  listAPIKeys: () => req<APIKey[]>("/api/me/apikeys"),
  createAPIKey: (name: string) =>
    req<{ key: APIKey; token: string }>("/api/me/apikeys", {
      method: "POST",
      body: JSON.stringify({ name }),
    }),
  revokeAPIKey: (keyId: string) =>
    req<{ status: string }>(`/api/me/apikeys/${encodeURIComponent(keyId)}`, { method: "DELETE" }),
};

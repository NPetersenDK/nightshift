import { useCallback, useEffect, useState } from "react";
import { Link, NavLink, Outlet, useRouteError } from "react-router";
import { api } from "./api";
import { AppCtx } from "./auth";
import { Dropdown } from "./design/Dropdown";
import { Login } from "./pages/Login";
import type { Me } from "./types";
import { VersionBadge } from "./VersionBadge";

const STORAGE_TEAM_KEY = "nightshift.activeTeamId";

export function Shell() {
  const [me, setMe] = useState<Me | null | undefined>(undefined);
  const [activeTeamId, setActiveTeamIdState] = useState<string>(
    () => localStorage.getItem(STORAGE_TEAM_KEY) ?? ""
  );
  const [activeRunCount, setActiveRunCount] = useState(0);

  const refreshMe = useCallback(async () => {
    try {
      const data = await api.me();
      setMe(data);
      setActiveTeamIdState((prev) => {
        if (prev && data.teams.some((t) => t.id === prev)) return prev;
        const first = data.teams[0]?.id ?? "";
        if (first) localStorage.setItem(STORAGE_TEAM_KEY, first);
        return first;
      });
    } catch {
      setMe(null);
    }
  }, []);

  const refreshActiveRuns = useCallback(async () => {
    try {
      const runs = await api.listRuns();
      const count = runs.filter((r) => r.status === "running" || r.status === "starting").length;
      setActiveRunCount(count);
    } catch {
      // ignore polling error
    }
  }, []);

  useEffect(() => {
    void refreshMe();
  }, [refreshMe]);

  useEffect(() => {
    if (!me) return;
    void refreshActiveRuns();
    const timer = window.setInterval(() => void refreshActiveRuns(), 15000);
    return () => window.clearInterval(timer);
  }, [me, refreshActiveRuns]);

  const setActiveTeamId = useCallback((id: string) => {
    setActiveTeamIdState(id);
    if (id) localStorage.setItem(STORAGE_TEAM_KEY, id);
  }, []);

  if (me === undefined) {
    return (
      <div className="center">
        <p className="muted">Loading Nightshift...</p>
      </div>
    );
  }
  if (me === null) {
    return <Login />;
  }

  const teams = me.teams ?? [];
  const activeTeam = teams.find((t) => t.id === activeTeamId) ?? teams[0] ?? null;

  return (
    <AppCtx.Provider
      value={{ me, teams, activeTeam, setActiveTeamId, refreshMe, activeRunCount, refreshActiveRuns }}
    >
      <div className="app">
        <header className="topbar">
          <Link to="/" className="brand">
            <i className="fa-solid fa-moon" aria-hidden="true" /> Nightshift
          </Link>
          <nav className="nav">
            <NavLink to="/" end>
              Board
            </NavLink>
            <NavLink to="/backlog">Backlog</NavLink>
            <NavLink to="/whiteboard">Whiteboard</NavLink>
            <NavLink to="/activity">Activity</NavLink>
            {me.role === "admin" && <NavLink to="/admin">Admin</NavLink>}
          </nav>
          <div className="spacer" />
          <div className="toolbar end">
            {teams.length > 0 && (
              <select
                className="team-select"
                aria-label="Active team"
                value={activeTeam?.id ?? ""}
                onChange={(e) => setActiveTeamId(e.target.value)}
              >
                {teams.map((t) => (
                  <option key={t.id} value={t.id}>
                    {t.name}
                  </option>
                ))}
              </select>
            )}
            {activeRunCount > 0 && (
              <Link to="/activity" className="badge ok live">
                <i className="fa-solid fa-play" aria-hidden="true" /> {activeRunCount} active
              </Link>
            )}
            <Dropdown
              label={
                <>
                  <i className="fa-solid fa-circle-user" aria-hidden="true" /> {me.name}
                </>
              }
            >
              <div className="dropdown-header">
                <i className="fa-solid fa-id-badge" aria-hidden="true" /> {me.role}
              </div>
              <Link className="dropdown-item" role="menuitem" to="/settings/tokens">
                <i className="fa-solid fa-key" aria-hidden="true" /> Credentials
              </Link>
              <Link className="dropdown-item" role="menuitem" to="/settings/apikeys">
                <i className="fa-solid fa-plug" aria-hidden="true" /> API Keys &amp; MCP
              </Link>
              <hr className="dropdown-divider" />
              <button
                className="dropdown-item"
                role="menuitem"
                onClick={() => {
                  window.location.href = "/auth/logout";
                }}
              >
                <i className="fa-solid fa-right-from-bracket" aria-hidden="true" /> Sign out
              </button>
            </Dropdown>
          </div>
        </header>
        <main className="content wide-content">
          <Outlet />
        </main>
        <footer className="footer muted">
          A project by NPetersen -{" "}
          <a href="https://github.com/NPetersenDK">
            <i className="fa-brands fa-github" aria-hidden="true" /> NPetersenDK
          </a>{" "}
          - <a href="https://nipetersen.dk">nipetersen.dk</a> -{" "}
          <a href="https://twitch.tv/NPetersen">
            <i className="fa-brands fa-twitch" aria-hidden="true" /> NPetersen
          </a>
          <VersionBadge />
        </footer>
      </div>
    </AppCtx.Provider>
  );
}

export function RootError() {
  const error = useRouteError();
  const msg = error instanceof Error ? error.message : String(error);
  return (
    <div className="center">
      <div className="card">
        <h2>Something went wrong</h2>
        <p className="muted">{msg}</p>
        <div>
          <button className="btn primary" onClick={() => window.location.reload()}>
            Reload
          </button>
        </div>
      </div>
    </div>
  );
}

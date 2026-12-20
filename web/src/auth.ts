import { createContext, useContext } from "react";
import type { Me, Team } from "./types";

export interface AppCtxValue {
  me: Me;
  teams: Team[];
  activeTeam: Team | null;
  setActiveTeamId: (id: string) => void;
  refreshMe: () => Promise<void>;
  activeRunCount: number;
  refreshActiveRuns: () => Promise<void>;
}

export const AppCtx = createContext<AppCtxValue | null>(null);

export function useApp(): AppCtxValue {
  const ctx = useContext(AppCtx);
  if (!ctx) throw new Error("AppCtx missing");
  return ctx;
}

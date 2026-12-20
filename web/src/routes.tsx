import { createBrowserRouter } from "react-router";
import { RootError, Shell } from "./App";
import { Activity } from "./pages/Activity";
import { Admin } from "./pages/Admin";
import { ApiKeys } from "./pages/ApiKeys";
import { Backlog } from "./pages/Backlog";
import { Board } from "./pages/Board";
import { Credentials } from "./pages/Credentials";

export const router = createBrowserRouter([
  {
    path: "/",
    Component: Shell,
    ErrorBoundary: RootError,
    children: [
      { index: true, Component: Board },
      { path: "backlog", Component: Backlog },
      { path: "activity", Component: Activity },
      { path: "admin", Component: Admin },
      { path: "settings/tokens", Component: Credentials },
      { path: "settings/apikeys", Component: ApiKeys },
    ],
  },
]);

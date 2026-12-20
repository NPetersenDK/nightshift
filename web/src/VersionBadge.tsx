import { useEffect, useState } from "react";
import { api } from "./api";

export function VersionBadge({ separator = true }: { separator?: boolean }) {
  const [ver, setVer] = useState<string>("dev");
  useEffect(() => {
    api
      .version()
      .then((r) => setVer(r.version))
      .catch(() => {});
  }, []);
  return (
    <>
      {separator && " - "}
      <span className="badge muted">{ver.startsWith("v") ? ver : `v${ver}`}</span>
    </>
  );
}

import { useEffect, useState } from "react";
import { api } from "../api";
import type { LoginProvider } from "../types";
import { VersionBadge } from "../VersionBadge";

export function Login() {
  const [providers, setProviders] = useState<LoginProvider[] | null>(null);
  const [oidcEnabled, setOidcEnabled] = useState(true);

  useEffect(() => {
    api
      .loginProviders()
      .then(setProviders)
      .catch(() => {
        setProviders([]);
        setOidcEnabled(false);
      });
  }, []);

  return (
    <div className="center">
      <div className="card login">
        <h1>
          <i className="fa-solid fa-moon" aria-hidden="true" /> Nightshift
        </h1>
        <p className="muted">Sign in with SSO to manage boards and run Claude Code agents.</p>

        {oidcEnabled ? (
          providers && providers.length > 0 ? (
            providers.map((p) => (
              <a
                key={p.hint || p.name}
                className="btn primary block"
                href={api.oidcLoginUrl(p.hint)}
              >
                <i className={p.icon || "fa-solid fa-right-to-bracket"} aria-hidden="true" />
                {p.name}
              </a>
            ))
          ) : (
            <a className="btn primary block" href={api.oidcLoginUrl()}>
              <i className="fa-solid fa-right-to-bracket" aria-hidden="true" />
              Sign in with SSO
            </a>
          )
        ) : (
          <div className="alert warn">
            OIDC login is not configured on this server. Ask an administrator to configure Keycloak.
          </div>
        )}

        <footer className="footer muted">
          <VersionBadge separator={false} />
        </footer>
      </div>
    </div>
  );
}

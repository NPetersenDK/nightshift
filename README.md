# Nightshift

Multi-team SCRUM/Kanban platform for running [Claude Code](https://claude.com/claude-code) inside isolated containers (Kubernetes Jobs in production, Docker locally). Data is stored in **Azure Storage Account Tables** (no Azure DevOps dependency, no chat transcripts stored).

## Features

- **Full SCRUM/Kanban Hierarchy**: `Feature -> User Story -> Task` + `Sprints`, drag-and-drop across **Start**, **In Progress**, and **Done**, repo inheritance (`Task -> Story -> Feature`), and `keepOpen` protection on Features.
- **Pure Keycloak OIDC Authentication**: `NIGHTSHIFTADMIN=admin`, `NightshiftUsers=member`, default `deny`. No local passwords or bootstrap admin accounts.
- **Multi-Team & Admin Panel**: Create teams, configure repositories and webhooks, assign logged-in users or pre-assign by email/username before their first login.
- **Bring Your Own Tokens**: Each user enters their own Claude OAuth token (`claude setup-token`) and GitHub token. Both are encrypted with AES-256-GCM at rest and never returned to the browser.
- **Manual + Auto-Queue Container Execution**:
  - **Start with Claude**: launches an isolated container immediately.
  - **Queue**: runs automatically via the background scheduler when your 5-hour session and weekly Claude usage allow.
  - **Live Activity**: container `stream-json` output streams live over SSE via a bounded in-memory ring buffer (never saved to the database).
- **MCP Server (`/mcp`)**: Streamable HTTP endpoint authenticated with Personal API Keys (`Authorization: Bearer ns_...`) for Claude Code, Cursor, and Antigravity.

## Deploy on Kubernetes (Helm)

1. Create a Secret in the target namespace with:
   - `session-key` (>=32 random bytes)
   - `encryption-key` (32 bytes or base64-encoded 32 bytes)
   - `oidc-client-secret`
   - `azure-storage-connection-string` (omit if using Workload Identity with `storage.tablesEndpoint`)
2. Configure Keycloak roles `NIGHTSHIFTADMIN` and `NightshiftUsers` on your client/realm so they appear in the `roles` claim.
3. Install the chart:

```sh
helm upgrade --install nightshift chart/ -n nightshift --create-namespace \
  --set image.tag=2.0.0 \
  --set configSecretName=nightshift-config \
  --set publicUrl=https://nightshift.example.com \
  --set oidc.issuer=https://auth.example.com/realms/main \
  --set oidc.clientId=nightshift \
  --set oidc.redirectUrl=https://nightshift.example.com/auth/oidc/callback
```

The chart creates a namespace-scoped `ServiceAccount`, `Role`, and `RoleBinding` allowing Nightshift to spawn `batch/v1` Jobs with Job-owned `Secret`s and stream Pod logs.

## Local Development

Start Azurite for local Azure Table Storage:

```sh
docker compose up -d azurite
```

Build the SPA and run the Go server:

```sh
cd web && npm install && npm run build && cd ..
NIGHTSHIFT_INSECURE_COOKIES=true \
NIGHTSHIFT_STORE_BACKEND=memory \
NIGHTSHIFT_RUNTIME=docker \
go run ./cmd/nightshift serve
```

(Or set `AZURE_STORAGE_CONNECTION_STRING` to point at Azurite on `127.0.0.1:10002`.)

## Verification & Tests

```sh
cd web && npm run build && cd ..
go vet ./...
go test -race ./...
go build -o nightshift ./cmd/nightshift
go build -tags agent -o nightshift-agent ./cmd/nightshift
```

## MCP Client Configuration

### OAuth Browser Login (Recommended)

Nightshift acts as an OAuth 2.1 bridge (RFC 9728 / RFC 8414 / RFC 7591 + PKCE S256) in front of your existing Keycloak OIDC client. Add the `/mcp` endpoint with no API key, and your AI client will pop up the Keycloak login window automatically:

```sh
claude mcp add --transport http nightshift https://nightshift.example.com/mcp
```

```json
{
  "mcpServers": {
    "nightshift": {
      "type": "http",
      "url": "https://nightshift.example.com/mcp"
    }
  }
}
```

### Personal API Key (Fallback for Scripts / Headless Clients)

Create a key in **API Keys & MCP** in the UI and pass it as a Bearer header:

```json
{
  "mcpServers": {
    "nightshift": {
      "type": "http",
      "url": "https://nightshift.example.com/mcp",
      "headers": {
        "Authorization": "Bearer ns_YOUR_KEY"
      }
    }
  }
}
```

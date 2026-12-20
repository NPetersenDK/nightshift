# Agent image: everything Claude needs to clone, build, test, open PRs and call `nightshift close`.
FROM --platform=$BUILDPLATFORM golang:1.27-trixie AS build
WORKDIR /src
ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -tags agent -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/nightshift ./cmd/nightshift

FROM mcr.microsoft.com/dotnet/sdk:10.0
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends git curl ca-certificates gnupg ripgrep jq python3 python3-pip python3-venv \
 && curl -fsSL https://deb.nodesource.com/setup_22.x | bash - \
 && apt-get install -y --no-install-recommends nodejs \
 && curl -fsSL https://cli.github.com/packages/githubcli-archive-keyring.gpg -o /usr/share/keyrings/githubcli.gpg \
 && echo "deb [arch=$(dpkg --print-architecture) signed-by=/usr/share/keyrings/githubcli.gpg] https://cli.github.com/packages stable main" > /etc/apt/sources.list.d/github-cli.list \
 && apt-get update && apt-get install -y --no-install-recommends gh \
 && rm -rf /var/lib/apt/lists/* \
 && npm install -g @anthropic-ai/claude-code @github/copilot \
 && (command -v pwsh >/dev/null 2>&1 || dotnet tool install --tool-path /usr/local/bin PowerShell)
COPY --from=golang:1.27-trixie /usr/local/go /usr/local/go
COPY --from=build /out/nightshift /usr/local/bin/nightshift
COPY docker/entrypoint.sh /usr/local/bin/entrypoint.sh
RUN sed -i 's/\r$//' /usr/local/bin/entrypoint.sh && chmod +x /usr/local/bin/entrypoint.sh \
 && useradd -m -s /bin/bash agent \
 && mkdir -p /work /home/agent/.claude /home/agent/.gemini && chown -R agent /work /home/agent
ENV PATH="/usr/local/go/bin:/home/agent/go/bin:/home/agent/.local/bin:${PATH}" DOTNET_CLI_TELEMETRY_OPTOUT=1 DOTNET_NOLOGO=1
USER agent
RUN curl -fsSL https://antigravity.google/cli/install.sh | bash || true
WORKDIR /work
ENTRYPOINT ["entrypoint.sh"]

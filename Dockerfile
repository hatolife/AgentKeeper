FROM golang:1.23-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -o /out/agentkeeper ./cmd/agentkeeper && \
    CGO_ENABLED=0 go build -trimpath -o /out/agent-endpoint ./cmd/agent-endpoint && \
    CGO_ENABLED=0 go build -trimpath -o /out/agent-proxy ./cmd/agent-proxy && \
    CGO_ENABLED=0 go build -trimpath -o /out/opencode-bridge ./cmd/opencode-bridge && \
    CGO_ENABLED=0 go build -trimpath -o /out/hardware-agent ./cmd/hardware-agent

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates git openssh-client bubblewrap && rm -rf /var/lib/apt/lists/* && \
    groupadd -g 10000 agentkeeper && useradd -u 10000 -g 10000 -m agentkeeper && \
    mkdir -p /agent/home /work/repo /work/trees /ak/state /ak/profiles/worker /ak/profiles/supervisor /ak/config /ak/trusted /ak/secrets /opt/agentkeeper/tools /run/agentkeeper-agents/worker /run/agentkeeper-agents/supervisor && \
    chown -R 10000:10000 /agent /work /ak /run/agentkeeper-agents
COPY --from=build /out/ /usr/local/bin/
ENV PATH=/opt/agentkeeper/tools:/usr/local/bin:/usr/bin:/bin
USER 10000:10000

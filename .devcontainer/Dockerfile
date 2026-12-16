FROM golang:1.26.4-bookworm

# Copy Node.js 22 LTS runtime (matching CI) for running Playground JS tests and pre-commit hooks
COPY --from=node:22-bookworm-slim /usr/local/bin/node /usr/local/bin/node

ARG USERNAME=vscode
ARG USER_UID=1000
ARG USER_GID=${USER_UID}

ARG GOLANGCI_LINT_VERSION=v2.15.0
ARG MOCKERY_VERSION=v3.9.2
ARG GOPLS_VERSION=v0.21.1
ARG DLV_VERSION=v1.27.2

# Install base CLI utilities, Redis client tools, and GitHub CLI
RUN apt-get update && apt-get install -y --no-install-recommends \
    bash-completion \
    ca-certificates \
    curl \
    gawk \
    git \
    gnupg \
    jq \
    make \
    redis-tools \
    sudo \
    && curl -fsSL https://cli.github.com/packages/githubcli-archive-keyring.gpg \
       | dd of=/usr/share/keyrings/githubcli-archive-keyring.gpg \
    && chmod go+r /usr/share/keyrings/githubcli-archive-keyring.gpg \
    && echo "deb [arch=$(dpkg --print-architecture) signed-by=/usr/share/keyrings/githubcli-archive-keyring.gpg] https://cli.github.com/packages stable main" \
       > /etc/apt/sources.list.d/github-cli.list \
    && apt-get update \
    && apt-get install -y --no-install-recommends gh \
    && rm -rf /var/lib/apt/lists/*

# Create non-root developer user with passwordless sudo
RUN groupadd --gid "${USER_GID}" "${USERNAME}" \
    && useradd --uid "${USER_UID}" --gid "${USER_GID}" -m -s /bin/bash "${USERNAME}" \
    && echo "${USERNAME} ALL=(ALL) NOPASSWD:ALL" > "/etc/sudoers.d/${USERNAME}" \
    && chmod 0440 "/etc/sudoers.d/${USERNAME}"

# Install pinned Go tooling globally so both vscode user and scripts can invoke them
RUN GOBIN=/usr/local/bin go install "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@${GOLANGCI_LINT_VERSION}" \
    && GOBIN=/usr/local/bin go install "github.com/vektra/mockery/v3@${MOCKERY_VERSION}" \
    && GOBIN=/usr/local/bin go install "golang.org/x/tools/gopls@${GOPLS_VERSION}" \
    && GOBIN=/usr/local/bin go install "github.com/go-delve/delve/cmd/dlv@${DLV_VERSION}" \
    && rm -rf /go/pkg/mod /root/.cache/go-build \
    && mkdir -p /go/pkg/mod /go/bin \
    && chown -R "${USER_UID}:${USER_GID}" /go \
    && printf 'export GOPATH=/go\nexport PATH=/go/bin:/usr/local/go/bin:$PATH\n' > /etc/profile.d/go-path.sh \
    && chmod 0644 /etc/profile.d/go-path.sh

USER ${USERNAME}

WORKDIR /workspaces/rate-limiter

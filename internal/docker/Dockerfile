FROM ubuntu:26.04

ARG DEBIAN_FRONTEND=noninteractive

# ── System packages ──────────────────────────────────────────────────────
RUN apt-get update && apt-get install -y --no-install-recommends \
    bc \
    build-essential \
    ca-certificates \
    cmake \
    curl \
    file \
    git \
    gnupg \
    jq \
    less \
    libffi-dev \
    libreadline-dev \
    libsqlite3-dev \
    libssl-dev \
    locales \
    man-db \
    openssh-client \
    pkg-config \
    python3 \
    python3-pip \
    python3-venv \
    ripgrep \
    software-properties-common \
    sudo \
    tmux \
    tree \
    unzip \
    vim \
    wget \
    zip \
    zlib1g-dev \
    && rm -rf /var/lib/apt/lists/*

# ── Helix editor ────────────────────────────────────────────────────────
ARG TARGETARCH
RUN HELIX_VERSION=$(curl -fsSL https://api.github.com/repos/helix-editor/helix/releases/latest | jq -r .tag_name) \
    && case "${TARGETARCH}" in \
         arm64) HELIX_ARCH="aarch64" ;; \
         *)     HELIX_ARCH="x86_64" ;; \
       esac \
    && curl -fsSL "https://github.com/helix-editor/helix/releases/download/${HELIX_VERSION}/helix-${HELIX_VERSION}-${HELIX_ARCH}-linux.tar.xz" \
       -o /tmp/helix.tar.xz \
    && mkdir -p /opt/helix \
    && tar xf /tmp/helix.tar.xz -C /opt/helix --strip-components=1 \
    && ln -s /opt/helix/hx /usr/local/bin/hx \
    && rm /tmp/helix.tar.xz

# ── Locale ───────────────────────────────────────────────────────────────
RUN locale-gen en_US.UTF-8
ENV LANG=en_US.UTF-8 LC_ALL=en_US.UTF-8

# ── Workspace ────────────────────────────────────────────────────────────
RUN mkdir -p /workspace

WORKDIR /workspace

#!/usr/bin/env bash
set -e

DEV_UID="${DEV_UID:-1000}"
DEV_GID="${DEV_GID:-1000}"
DEV_USER="${DEV_USER:-dev}"
HOME_DIR="/home/$DEV_USER"

# ── Cost calculation ────────────────────────────────────────────────────────
calc_cost() {
    local jsonl_files=("$@")
    if [[ ${#jsonl_files[@]} -eq 0 ]]; then
        echo "0 0 0 0 0.00"
        return
    fi

    cat "${jsonl_files[@]}" 2>/dev/null | jq -r '
        select(.type == "assistant" and .message.usage != null) |
        .message.model as $model |
        .message.usage |
        (if ($model | test("opus")) then
            [15, 18.75, 1.50, 75]
        elif ($model | test("haiku")) then
            [0.80, 1.00, 0.08, 4]
        else
            [3, 3.75, 0.30, 15]
        end) as $prices |
        (if ($model | test("opus")) then "opus"
        elif ($model | test("haiku")) then "haiku"
        else "sonnet" end) as $tier |
        (.input_tokens // 0) as $in |
        (.cache_creation_input_tokens // 0) as $cw |
        (.cache_read_input_tokens // 0) as $cr |
        (.output_tokens // 0) as $out |
        {tier: $tier, in: $in, cw: $cw, cr: $cr, out: $out,
         cost: (($in * $prices[0] + $cw * $prices[1] + $cr * $prices[2] + $out * $prices[3]) / 1000000)}
    ' 2>/dev/null | jq -sr '
        group_by(.tier) |
        map({
            tier: .[0].tier,
            in: (map(.in) | add // 0),
            cw: (map(.cw) | add // 0),
            cr: (map(.cr) | add // 0),
            out: (map(.out) | add // 0),
            cost: (map(.cost) | add // 0)
        }) |
        . as $models |
        ($models | map(.in) | add // 0) as $tin |
        ($models | map(.cw) | add // 0) as $tcw |
        ($models | map(.cr) | add // 0) as $tcr |
        ($models | map(.out) | add // 0) as $tout |
        ($models | map(.cost) | add // 0) as $tcost |
        ($models | map("\(.tier) \(.in) \(.cw) \(.cr) \(.out) \(.cost)") | join("\n")) +
        "\ntotal \($tin) \($tcw) \($tcr) \($tout) \($tcost)"
    ' 2>/dev/null || echo "total 0 0 0 0 0.00"
}

format_tokens() {
    local n=${1%%.*}
    n=${n:-0}
    if [[ $n -ge 1000000 ]]; then
        printf "%.1fM" "$(echo "$n / 1000000" | bc -l)"
    elif [[ $n -ge 1000 ]]; then
        printf "%.1fK" "$(echo "$n / 1000" | bc -l)"
    else
        echo "$n"
    fi
}

print_cost_summary() {
    local label="$1"
    shift
    local cost_output="$*"

    local models=() total_line=""
    while IFS= read -r line; do
        [[ -z "$line" ]] && continue
        local tier="${line%% *}"
        if [[ "$tier" == "total" ]]; then
            total_line="$line"
        else
            models+=("$line")
        fi
    done <<< "$cost_output"

    local t_in t_cw t_cr t_out t_cost
    read -r _ t_in t_cw t_cr t_out t_cost <<< "$total_line"
    t_in=${t_in%%.*}; t_in=${t_in//[^0-9]/}; t_in=${t_in:-0}
    t_cw=${t_cw%%.*}; t_cw=${t_cw//[^0-9]/}; t_cw=${t_cw:-0}
    t_cr=${t_cr%%.*}; t_cr=${t_cr//[^0-9]/}; t_cr=${t_cr:-0}
    t_out=${t_out%%.*}; t_out=${t_out//[^0-9]/}; t_out=${t_out:-0}
    t_cost=$(printf "%.2f" "${t_cost:-0}")
    local t_total=$((t_in + t_cw + t_cr + t_out))

    echo ""
    echo -e "  \033[1;37m$label\033[0m"

    for mline in "${models[@]}"; do
        local tier m_in m_cw m_cr m_out m_cost
        read -r tier m_in m_cw m_cr m_out m_cost <<< "$mline"
        m_in=${m_in%%.*}; m_in=${m_in//[^0-9]/}; m_in=${m_in:-0}
        m_cw=${m_cw%%.*}; m_cw=${m_cw//[^0-9]/}; m_cw=${m_cw:-0}
        m_cr=${m_cr%%.*}; m_cr=${m_cr//[^0-9]/}; m_cr=${m_cr:-0}
        m_out=${m_out%%.*}; m_out=${m_out//[^0-9]/}; m_out=${m_out:-0}
        m_cost=$(printf "%.2f" "${m_cost:-0}")
        local m_total=$((m_in + m_cw + m_cr + m_out))
        printf "  \033[1;35m%-10s\033[0m \033[1;36m%10s\033[0m tokens  \033[1;32m\$%s\033[0m\n" "$tier" "$(format_tokens $m_total)" "$m_cost"
    done

    if [[ ${#models[@]} -gt 1 ]]; then
        echo -e "  \033[0;37m────────────────────────────────────\033[0m"
        printf "  \033[1;37m%-10s\033[0m \033[1;36m%10s\033[0m tokens  \033[1;32m\$%s\033[0m\n" "total" "$(format_tokens $t_total)" "$t_cost"
    fi
    echo ""
}

# ── Usage mode (read-only, no user setup needed) ────────────────────────────
if [[ "${1:-}" == "--usage" ]]; then
    CLAUDE_DIR="$HOME_DIR/.claude"
    if [[ ! -d "$CLAUDE_DIR" ]]; then
        echo -e "\033[1;31m  ✖ No Claude data found\033[0m"
        exit 1
    fi

    echo ""
    echo -e "\033[1;35m  ⚡ MEGACLAWD USAGE REPORT\033[0m"

    SESSION_COUNT=0
    GRAND_INPUT=0 GRAND_CW=0 GRAND_CR=0 GRAND_OUT=0 GRAND_COST=0
    ALL_MODEL_LINES=""

    for session_file in "$CLAUDE_DIR"/projects/*/[0-9a-f]*.jsonl; do
        [[ -f "$session_file" ]] || continue
        SESSION_COUNT=$((SESSION_COUNT + 1))

        session_id=$(basename "$session_file" .jsonl)
        session_dir=$(dirname "$session_file")/${session_id}

        files=("$session_file")
        if [[ -d "${session_dir}/subagents" ]]; then
            for sf in "${session_dir}/subagents"/*.jsonl; do
                [[ -f "$sf" ]] && files+=("$sf")
            done
        fi

        cost_output="$(calc_cost "${files[@]}")"
        total_line=$(echo "$cost_output" | grep "^total " || echo "total 0 0 0 0 0.00")
        read -r _ s_in s_cw s_cr s_out s_cost <<< "$total_line"

        ts=$(jq -r 'select(.type == "user") | .timestamp' "$session_file" 2>/dev/null | head -1)
        first_msg=$(jq -r 'select(.type == "user" and .message.role == "user") | .message.content' "$session_file" 2>/dev/null | head -c 60 | head -1)
        [[ ${#first_msg} -ge 59 ]] && first_msg="${first_msg}..."

        date_str="${ts:0:10} ${ts:11:5}"
        s_cost_fmt=$(printf "%.2f" "${s_cost:-0}")
        printf "\033[0;37m  %s\033[0m  \033[1;32m\$%-8s\033[0m  \033[0;37m%s\033[0m\n" "$date_str" "$s_cost_fmt" "$first_msg"

        GRAND_INPUT=$((GRAND_INPUT + ${s_in%%.*}))
        GRAND_CW=$((GRAND_CW + ${s_cw%%.*}))
        GRAND_CR=$((GRAND_CR + ${s_cr%%.*}))
        GRAND_OUT=$((GRAND_OUT + ${s_out%%.*}))
        GRAND_COST=$(echo "$GRAND_COST + ${s_cost:-0}" | bc -l)
        ALL_MODEL_LINES+=$(echo "$cost_output" | grep -v "^total ")$'\n'
    done

    GRAND_COST_OUTPUT=$(echo "$ALL_MODEL_LINES" | awk '
        NF >= 6 { in_t[$1]+=$2; cw[$1]+=$3; cr[$1]+=$4; out[$1]+=$5; cost[$1]+=$6 }
        END {
            for (t in cost) printf "%s %d %d %d %d %.6f\n", t, in_t[t], cw[t], cr[t], out[t], cost[t]
            tin=0; tcw=0; tcr=0; tout=0; tcost=0
            for (t in cost) { tin+=in_t[t]; tcw+=cw[t]; tcr+=cr[t]; tout+=out[t]; tcost+=cost[t] }
            printf "total %d %d %d %d %.6f\n", tin, tcw, tcr, tout, tcost
        }')
    echo ""
    echo -e "\033[0;37m  ── $SESSION_COUNT session(s) ──\033[0m"
    print_cost_summary "All Sessions Total" "$GRAND_COST_OUTPUT"
    exit 0
fi

# ── Create group & user matching host IDs ────────────────────────────────
EXISTING_USER=$(getent passwd "$DEV_UID" | cut -d: -f1 || true)
if [[ -n "$EXISTING_USER" && "$EXISTING_USER" != "$DEV_USER" ]]; then
    userdel "$EXISTING_USER" 2>/dev/null || true
fi
EXISTING_GROUP=$(getent group "$DEV_GID" | cut -d: -f1 || true)
if [[ -n "$EXISTING_GROUP" && "$EXISTING_GROUP" != "$DEV_USER" ]]; then
    groupdel "$EXISTING_GROUP" 2>/dev/null || true
fi

sed -i 's/^UID_MIN.*/UID_MIN 500/' /etc/login.defs 2>/dev/null || true
sed -i 's/^GID_MIN.*/GID_MIN 500/' /etc/login.defs 2>/dev/null || true

if ! getent group "$DEV_GID" >/dev/null 2>&1; then
    groupadd -g "$DEV_GID" "$DEV_USER"
fi

if ! id "$DEV_USER" >/dev/null 2>&1; then
    useradd -M -u "$DEV_UID" -g "$DEV_GID" -s /bin/bash -d "$HOME_DIR" "$DEV_USER"
fi

echo "$DEV_USER ALL=(ALL) NOPASSWD:ALL" > "/etc/sudoers.d/$DEV_USER"
chmod 440 "/etc/sudoers.d/$DEV_USER"

# ── Ensure home dir ownership (volume may be fresh) ──────────────────────
chown "$DEV_UID:$DEV_GID" "$HOME_DIR"

# ── Bootstrap Claude Code + mise (first run only, cached in volume) ──────
CLAUDE_BIN="$HOME_DIR/.local/bin/claude"
MISE_BIN="$HOME_DIR/.local/bin/mise"

run_as_user() { su - "$DEV_USER" -c "$*"; }

if [[ ! -x "$CLAUDE_BIN" ]]; then
    echo ""
    echo -e "\033[1;35m⚡\033[0m \033[1mFirst run — bootstrapping tools\033[0m"
    echo -e "\033[0;37m   Installing Claude Code + mise (~30s)\033[0m"
    echo -e "\033[0;37m   This is cached in a Docker volume for future runs.\033[0m"
    echo ""

    echo -e "\033[1;36m  [1/2]\033[0m Installing Claude Code..."
    run_as_user 'curl -fsSL https://claude.ai/install.sh | bash' 2>&1

    echo -e "\033[1;36m  [2/2]\033[0m Installing mise..."
    run_as_user 'curl -fsSL https://mise.run | sh' 2>&1 | tail -1

    echo ""
    echo -e "\033[1;32m  ✔ Bootstrap complete!\033[0m"
    echo ""
fi

# ── Ensure claude + mise in bashrc ───────────────────────────────────────
BASHRC="$HOME_DIR/.bashrc"
MEGACLAWD_MARKER='# --- megaclawd-env ---'
if ! grep -qF "$MEGACLAWD_MARKER" "$BASHRC" 2>/dev/null; then
    {
        echo "$MEGACLAWD_MARKER"
        echo 'export PATH="$HOME/.local/bin:$PATH"'
        echo 'eval "$($HOME/.local/bin/mise activate bash)"'
    } >> "$BASHRC"
    chown "$DEV_UID:$DEV_GID" "$BASHRC"
fi

# ── Fix workspace ownership ─────────────────────────────────────────────
chown "$DEV_UID:$DEV_GID" /workspace

# ── Install project tools if mise config present ─────────────────────────
cd /workspace

SETUP_CMD=""
if [[ -f .mise.toml ]] || [[ -f .tool-versions ]] || [[ -f mise.toml ]]; then
    SETUP_CMD="$MISE_BIN trust 2>/dev/null; echo -e '\033[1;35m▸\033[0m Installing project tools...'; $MISE_BIN install --yes 2>/dev/null; "
fi

# ── Install pre-configured mise tools from MEGA_MISE_TOOLS ──────────────
if [[ -n "${MEGA_MISE_TOOLS:-}" ]]; then
    SETUP_CMD="${SETUP_CMD}echo -e '\033[1;35m▸\033[0m Installing configured mise tools...'; "
    IFS=',' read -ra TOOLS <<< "$MEGA_MISE_TOOLS"
    for tool in "${TOOLS[@]}"; do
        tool=$(echo "$tool" | xargs)  # trim whitespace
        if [[ -n "$tool" ]]; then
            SETUP_CMD="${SETUP_CMD}$MISE_BIN use -g $tool 2>/dev/null; "
        fi
    done
fi

if [[ -n "$SETUP_CMD" ]]; then
    su - "$DEV_USER" -c "cd /workspace && ${SETUP_CMD}true"
fi

# ── Capture installed mise tools for Claude context ──────────────────────
MISE_TOOL_LIST=""
MISE_TASK_LIST=""
if [[ -f /workspace/.mise.toml ]] || [[ -f /workspace/.tool-versions ]] || [[ -f /workspace/mise.toml ]]; then
    MISE_TOOL_LIST=$(su - "$DEV_USER" -c "cd /workspace && $MISE_BIN ls --current 2>/dev/null" || true)
    MISE_TASK_LIST=$(su - "$DEV_USER" -c "cd /workspace && $MISE_BIN tasks ls 2>/dev/null" || true)
    if [[ -n "$MISE_TOOL_LIST" ]]; then
        echo -e "\033[1;35m▸\033[0m Mise tools installed:"
        echo "$MISE_TOOL_LIST" | while IFS= read -r line; do
            [[ -n "$line" ]] && echo -e "  \033[0;37m$line\033[0m"
        done
    fi
    if [[ -n "$MISE_TASK_LIST" ]]; then
        echo -e "\033[1;35m▸\033[0m Mise tasks available:"
        echo "$MISE_TASK_LIST" | while IFS= read -r line; do
            [[ -n "$line" ]] && echo -e "  \033[0;37m$line\033[0m"
        done
    fi
fi

# ── Drop privileges and launch ───────────────────────────────────────────
export HOME="$HOME_DIR" USER="$DEV_USER" LOGNAME="$DEV_USER"

# ── Parse entrypoint args ───────────────────────────────────────────────
SHELL_MODE=false
RESUME_ID=""
for arg in "$@"; do
    case "$arg" in
        --shell)    SHELL_MODE=true ;;
        --resume)   :;; # next arg is the ID
        --usage)    :;; # handled above
        *)
            if [[ "${PREV_ARG:-}" == "--resume" ]]; then
                RESUME_ID="$arg"
            fi
            ;;
    esac
    PREV_ARG="$arg"
done
RESUME_ID="${RESUME_ID:-${MEGA_RESUME:-}}"

if $SHELL_MODE; then
    exec setpriv --reuid="$DEV_UID" --regid="$DEV_GID" --init-groups bash --login
else
    # ── Write CLAUDE.md with system prompt ───────────────────────────────
    mkdir -p "$HOME_DIR/.claude"

    if [[ -n "${MEGA_SYSTEM_PROMPT:-}" ]]; then
        echo "$MEGA_SYSTEM_PROMPT" > "$HOME_DIR/.claude/CLAUDE.md"
    fi

    # Append mise tool/task info so Claude knows what's available
    if [[ -n "$MISE_TOOL_LIST" || -n "$MISE_TASK_LIST" ]]; then
        {
            echo ""
            echo "## Installed Tools (via mise)"
            echo ""
            if [[ -n "$MISE_TOOL_LIST" ]]; then
                echo "The following tools are installed and on your PATH:"
                echo '```'
                echo "$MISE_TOOL_LIST"
                echo '```'
                echo ""
            fi
            if [[ -n "$MISE_TASK_LIST" ]]; then
                echo "Available mise tasks (run with \`mise run <task>\`):"
                echo '```'
                echo "$MISE_TASK_LIST"
                echo '```'
                echo ""
            fi
            echo "**IMPORTANT:** Always prefer using these mise-provided tools for building, testing, linting, and formatting."
            echo "Run \`mise ls\` to see versions. Run \`mise tasks\` to see available tasks."
        } >> "$HOME_DIR/.claude/CLAUDE.md"
    fi
    chown -R "$DEV_UID:$DEV_GID" "$HOME_DIR/.claude"

    # ── Build claude launch command ───────────────────────────────────────
    CLAUDE_ARGS="--dangerously-skip-permissions"
    if [[ -n "$RESUME_ID" ]]; then
        CLAUDE_ARGS="$CLAUDE_ARGS --resume $RESUME_ID"
    fi
    if [[ -n "${MEGA_PROMPT:-}" ]]; then
        CLAUDE_ARGS="$CLAUDE_ARGS -p $(printf '%q' "$MEGA_PROMPT")"
    fi

    echo -e "\033[1;35m▸\033[0m Launching Claude Code \033[0;37m(skip-permissions)\033[0m"
    if [[ -n "$RESUME_ID" ]]; then
        echo -e "\033[1;35m▸\033[0m Resuming session \033[1;36m${RESUME_ID}\033[0m"
    fi
    echo ""

    CLAUDE_DIR="$HOME_DIR/.claude"
    TIMESTAMP_MARKER=$(mktemp -p "${CLAUDE_DIR}" .ts_marker.XXXXXX 2>/dev/null || mktemp)
    chown "$DEV_UID:$DEV_GID" "$TIMESTAMP_MARKER"

    # ── Write tmux config ───────────────────────────────────────────────────
    TMUX_CONF="$HOME_DIR/.tmux.conf"
    cat > "$TMUX_CONF" <<'TMUX_EOF'
set -g default-terminal "screen-256color"
set -ga terminal-overrides ",*256col*:Tc"

set -g mouse on

set -g base-index 1
setw -g pane-base-index 1

set -g renumber-windows on

set -sg escape-time 0

set -g status-interval 1

set -g status-style bg=colour235,fg=colour255
set -g status-left-length 50
set -g status-left "#[fg=colour232,bg=colour39,bold] #S #[fg=colour39,bg=colour235,nobold]"
set -g status-right-length 80
set -g status-right "#[fg=colour245,bg=colour235] ^b c:claude  ^b C:shell #[fg=colour240,bg=colour235]#[fg=colour250,bg=colour240] %Y-%m-%d #[fg=colour252]#[fg=colour16,bg=colour252,bold] %H:%M:%S "

setw -g window-status-format "#[fg=colour245,bg=colour235] #I #[fg=colour245,bg=colour235] #W "
setw -g window-status-current-format "#[fg=colour235,bg=colour39]#[fg=colour232,bg=colour39,bold] #I  #W #[fg=colour39,bg=colour235,nobold]"

set -g pane-border-style fg=colour240
set -g pane-active-border-style fg=colour39,bg=default

set -g pane-border-status top
set -g pane-border-format "#[fg=colour240,bg=colour235] #P: #T "
setw -g pane-active-border-style fg=colour39,bold
setw -g window-active-style bg=terminal
setw -g window-style bg=colour234

set -g display-panes-colour colour240
set -g display-panes-active-colour colour39

set -g message-style bg=colour235,fg=colour39,bold

bind | split-window -h -c "#{pane_current_path}"
bind - split-window -v -c "#{pane_current_path}"
unbind '"'
unbind %

# ctrl+B c = new Claude Code instance
bind c new-window -n "claude" -c /workspace "$HOME/.local/bin/claude --dangerously-skip-permissions"
# ctrl+B C = new shell
bind C new-window -n "shell" -c /workspace

bind h select-pane -L
bind j select-pane -D
bind k select-pane -U
bind l select-pane -R

bind -r H resize-pane -L 5
bind -r J resize-pane -D 5
bind -r K resize-pane -U 5
bind -r L resize-pane -R 5

bind r source-file ~/.tmux.conf \; display "Reloaded!"

setw -g mode-keys vi
bind -T copy-mode-vi v send -X begin-selection
bind -T copy-mode-vi y send -X copy-selection-and-cancel
TMUX_EOF
    chown "$DEV_UID:$DEV_GID" "$TMUX_CONF"

    # ── Launch inside tmux ──────────────────────────────────────────────────
    set +e
    setpriv --reuid="$DEV_UID" --regid="$DEV_GID" --init-groups \
        tmux new-session -s megaclawd -n claude \
        "cd /workspace && $CLAUDE_BIN $CLAUDE_ARGS"
    CLAUDE_EXIT=$?
    set -e

    # ── Session cost summary ────────────────────────────────────────────────
    SESSION_FILES=()
    while IFS= read -r f; do
        [[ -n "$f" ]] && SESSION_FILES+=("$f")
    done < <(find "$CLAUDE_DIR" -name "*.jsonl" -newer "$TIMESTAMP_MARKER" \
        -regex '.*/[0-9a-f].*\.jsonl' 2>/dev/null)
    rm -f "$TIMESTAMP_MARKER"

    if [[ ${#SESSION_FILES[@]} -gt 0 ]]; then
        cost_output="$(calc_cost "${SESSION_FILES[@]}")"
        total_cost=$(echo "$cost_output" | grep "^total " | awk '{print $6}')
        total_cost=$(printf "%.2f" "${total_cost:-0}")
        if [[ "$total_cost" != "0.00" && "$total_cost" != "0" ]]; then
            print_cost_summary "Session Cost" "$cost_output"
        fi
    fi

    exit $CLAUDE_EXIT
fi

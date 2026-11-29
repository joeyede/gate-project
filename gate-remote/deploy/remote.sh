# Runs ON THE PI. `make deploy` / `make rollback` copy it next to the binary and run:
#   sh <dir>/gate-remote-deploy.sh deploy   <bin> <service> <dir> <sha256>
#   sh <dir>/gate-remote-deploy.sh rollback <bin> <service> <dir>
# (Copied rather than piped into `sh -s`, so commands that read stdin cannot eat the script.)
# POSIX sh (dash on Raspberry Pi OS). No `set -e`: every failure is handled explicitly so
# the logs are always printed and a failed deploy always rolls back.
#
# Binaries in <dir>:
#   <bin>           running binary
#   <bin>.new       upload in progress / awaiting swap
#   <bin>.prev      the binary before the last deploy (what rollback restores)
#   <bin>.prev2     the one before that
#   <bin>.failed    the last deploy that failed verification
#   <bin>.rolledback  the binary replaced by the last `make rollback`
#
# A deploy is verified by waiting for the new process to log "Presence: online", which
# gate-remote only does once it is connected AND subscribed to the control topic.

set -u

MODE=${1:-}
BIN=${2:-}
SERVICE=${3:-}
DIR=${4:-}
SHA=${5:-}
VERIFY_TIMEOUT=${VERIFY_TIMEOUT:-30}

say() { printf '%s\n' "==> $*"; }
err() { printf '%s\n' "!!! $*" >&2; }

if [ -z "$MODE" ] || [ -z "$BIN" ] || [ -z "$SERVICE" ] || [ -z "$DIR" ]; then
    err "usage: sh gate-remote-deploy.sh deploy|rollback <bin> <service> <dir> [sha256]"
    exit 2
fi

cd "$DIR" || { err "cannot cd to $DIR"; exit 1; }

# The journal of a system unit may need root; fall back to the user's own access
# (e.g. membership of the adm or systemd-journal group). -n: never prompt for a password.
jctl() {
    sudo -n journalctl "$@" 2>/dev/null || journalctl "$@"
}

svc() {
    sudo -n systemctl "$@" "$SERVICE"
}

show_logs() {
    say "Last ${1} journal lines for $SERVICE:"
    jctl -u "$SERVICE" -n "$1" --no-pager
}

# wait_online <since>: succeed once the service's current main process has logged
# "Presence: online" after <since> ("YYYY-MM-DD HH:MM:SS"), within VERIFY_TIMEOUT seconds.
wait_online() {
    since=$1
    waited=0
    while [ "$waited" -lt "$VERIFY_TIMEOUT" ]; do
        sleep 2
        waited=$((waited + 2))
        # (not --value, which older systemd lacks)
        pid=$(systemctl show -p MainPID "$SERVICE" 2>/dev/null | sed 's/^MainPID=//')
        if [ -n "$pid" ] && [ "$pid" != "0" ] &&
            jctl -u "$SERVICE" --since "$since" --no-pager -o short 2>/dev/null |
            grep -q "\[$pid\]: .*Presence: online"; then
            say "$SERVICE is online (PID $pid, after ${waited}s)"
            return 0
        fi
    done
    err "$SERVICE did not report 'Presence: online' within ${VERIFY_TIMEOUT}s"
    return 1
}

# restart_and_verify: (re)start the service and wait for it to come online.
restart_and_verify() {
    start=$(date '+%Y-%m-%d %H:%M:%S')
    if ! svc restart; then
        err "systemctl restart $SERVICE failed (is the unit installed? see deploy/deploy.md)"
        return 1
    fi
    wait_online "$start"
}

# Verification reads the journal; if we cannot read it every deploy would be rolled back,
# so check before touching anything. (Skipped on a fresh Pi that has never run it.)
check_journal() {
    if [ -f "$BIN" ] && ! jctl -u "$SERVICE" -n 1 -q --no-pager 2>/dev/null | grep -q .; then
        err "cannot read any journal lines for $SERVICE (verification needs them: passwordless sudo or the systemd-journal group); nothing changed"
        return 1
    fi
    return 0
}

# Stopping and restarting need passwordless sudo; check before touching anything.
check_sudo() {
    if ! sudo -n -l systemctl restart "$SERVICE" >/dev/null 2>&1 ||
        ! sudo -n -l systemctl stop "$SERVICE" >/dev/null 2>&1; then
        err "passwordless 'sudo systemctl stop/restart $SERVICE' is not allowed; nothing changed"
        return 1
    fi
    return 0
}

do_deploy() {
    if [ ! -f "$BIN.new" ]; then
        err "$DIR/$BIN.new not found (upload failed?)"
        exit 1
    fi
    if [ -n "$SHA" ]; then
        got=$(sha256sum "$BIN.new" | cut -d' ' -f1)
        if [ "$got" != "$SHA" ]; then
            err "checksum mismatch for $BIN.new (got $got, want $SHA); nothing changed"
            rm -f "$BIN.new"
            exit 1
        fi
        say "checksum ok"
    fi
    check_sudo || exit 1
    check_journal || exit 1
    chmod +x "$BIN.new" || exit 1

    say "Stopping $SERVICE"
    svc stop || err "stop failed (continuing: restart below replaces it)"

    had_old=0
    if [ -f "$BIN" ]; then
        if [ -f "$BIN.prev" ]; then
            mv -f "$BIN.prev" "$BIN.prev2" || { err "cannot rotate $BIN.prev"; svc start; exit 1; }
        fi
        mv -f "$BIN" "$BIN.prev" || { err "cannot keep $BIN as $BIN.prev"; svc start; exit 1; }
        had_old=1
    else
        say "No existing $BIN (fresh install): nothing to keep"
    fi
    if ! mv -f "$BIN.new" "$BIN"; then
        err "cannot move $BIN.new into place"
        [ "$had_old" = 1 ] && mv -f "$BIN.prev" "$BIN" && svc start
        exit 1
    fi

    say "Starting new $BIN"
    if restart_and_verify; then
        show_logs 15
        if [ "$had_old" = 1 ]; then
            say "Deploy OK (previous binary kept as $BIN.prev; 'make rollback' restores it)"
        else
            say "Deploy OK"
        fi
        exit 0
    fi

    show_logs 30
    if [ "$had_old" != 1 ]; then
        err "Deploy FAILED and there is no previous binary to roll back to"
        exit 1
    fi
    err "Deploy FAILED: rolling back to the previous binary"
    svc stop
    mv -f "$BIN" "$BIN.failed"
    mv -f "$BIN.prev" "$BIN"
    [ -f "$BIN.prev2" ] && mv -f "$BIN.prev2" "$BIN.prev"
    if restart_and_verify; then
        say "Rolled back; the previous binary is online. Failed build kept as $BIN.failed"
    else
        err "Rolled back, but the previous binary did not report online either"
    fi
    show_logs 15
    exit 1
}

do_rollback() {
    if [ ! -f "$BIN.prev" ]; then
        err "no $DIR/$BIN.prev to roll back to; nothing changed"
        exit 1
    fi
    check_sudo || exit 1
    check_journal || exit 1
    say "Stopping $SERVICE"
    svc stop || err "stop failed (continuing)"
    if [ -f "$BIN" ]; then
        mv -f "$BIN" "$BIN.rolledback" || { err "cannot move $BIN aside"; svc start; exit 1; }
    fi
    mv -f "$BIN.prev" "$BIN" || { err "cannot restore $BIN.prev"; exit 1; }
    [ -f "$BIN.prev2" ] && mv -f "$BIN.prev2" "$BIN.prev"
    say "Starting restored $BIN"
    if restart_and_verify; then
        show_logs 15
        say "Rollback OK (replaced binary kept as $BIN.rolledback)"
        exit 0
    fi
    show_logs 30
    err "Rollback done but $SERVICE did not report online"
    exit 1
}

case "$MODE" in
deploy) do_deploy ;;
rollback) do_rollback ;;
*)
    err "unknown mode: $MODE"
    exit 2
    ;;
esac

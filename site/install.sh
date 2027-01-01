#!/bin/sh
# Visum installer for macOS and Linux (POSIX sh).
# All logic runs inside main() at the bottom so an interrupted download does nothing.

main() {
    set -eu

    visum_uninstall=0
    if [ "${VISUM_UNINSTALL:-0}" = "1" ]; then
        visum_uninstall=1
    fi

    while [ "$#" -gt 0 ]; do
        case "$1" in
            --uninstall)
                visum_uninstall=1
                shift
                ;;
            -h|--help)
                printf '%s\n' "Usage: install.sh [--uninstall]"
                return 0
                ;;
            *)
                printf 'Error: unknown option: %s\n' "$1" >&2
                return 2
                ;;
        esac
    done

    visum_base="${VISUM_BASE_URL:-https://github.com/human-in-command/visum/releases/latest/download}"
    visum_base="${visum_base%/}"
    visum_bin_dir="${HOME}/.local/bin"
    visum_target="${visum_bin_dir}/visum"

    if [ "$visum_uninstall" -eq 1 ]; then
        visum_do_uninstall "$visum_target"
        return $?
    fi

    visum_os=$(uname -s)
    visum_arch=$(uname -m)
    case "${visum_os}-${visum_arch}" in
        Darwin-arm64)              visum_file="visum-macos-arm64" ;;
        Darwin-x86_64)             visum_file="visum-macos-x86_64" ;;
        Linux-x86_64)              visum_file="visum-linux-x86_64" ;;
        Linux-aarch64|Linux-arm64) visum_file="visum-linux-arm64" ;;
        *)
            printf 'Error: unsupported system: %s (%s). Visum supports Linux (x86_64, arm64) and macOS (Apple Silicon, Intel).\n' "$visum_os" "$visum_arch" >&2
            return 1
            ;;
    esac

    if [ "$visum_os" = "Linux" ]; then
        if ldd --version 2>&1 | grep -qi musl || ls /lib/ld-musl-*.so* >/dev/null 2>&1 || [ -f /etc/alpine-release ]; then
            printf '%s\n' "Error: this system uses musl (such as Alpine Linux), which is not supported by the release binary." >&2
            printf '%s\n' "Use the Docker image instead: ghcr.io/human-in-command/visum:latest" >&2
            return 1
        fi
    fi

    if ! command -v curl >/dev/null 2>&1; then
        printf '%s\n' "Error: curl is required to download Visum. Install curl and try again." >&2
        return 1
    fi

    if [ -L "$visum_target" ]; then
        printf 'Error: %s is a symbolic link; not replacing it.\n' "$visum_target" >&2
        return 1
    fi

    visum_installed_ver=""
    if [ -e "$visum_target" ]; then
        if [ ! -x "$visum_target" ]; then
            printf 'Error: %s exists and is not executable; not replacing it.\n' "$visum_target" >&2
            return 1
        fi
        visum_ver_out=$("$visum_target" --version 2>/dev/null || true)
        case "$visum_ver_out" in
            "visum "*)
                visum_installed_ver=${visum_ver_out#visum }
                ;;
            *)
                printf 'Error: could not read version from %s; not replacing it.\n' "$visum_target" >&2
                return 1
                ;;
        esac
        case "$visum_installed_ver" in
            *-rc*)
                printf 'Error: installed Visum is a test version (%s); not replacing it automatically.\n' "$visum_installed_ver" >&2
                return 1
                ;;
        esac
        if ! visum_is_stable_semver "$visum_installed_ver"; then
            printf 'Error: installed Visum (%s) appears to be built from source; not replacing it.\n' "$visum_installed_ver" >&2
            return 1
        fi
    fi

    visum_tmp=$(mktemp -d)
    visum_staged=""
    trap 'visum_cleanup' EXIT
    trap 'visum_cleanup; exit 130' INT
    trap 'visum_cleanup; exit 143' TERM

    visum_target_ver=""
    if curl -fsSL "$visum_base/changelog.json" -o "$visum_tmp/changelog.json" 2>/dev/null; then
        visum_target_ver=$(awk -F'"' '/"version"[[:space:]]*:/ { print $4; exit }' "$visum_tmp/changelog.json" 2>/dev/null || true)
        if ! visum_is_stable_semver "$visum_target_ver"; then
            visum_target_ver=""
        fi
    fi

    if [ -n "$visum_installed_ver" ] && [ -n "$visum_target_ver" ]; then
        visum_cmp=$(visum_semver_cmp "$visum_installed_ver" "$visum_target_ver")
        if [ "$visum_cmp" -eq 0 ]; then
            visum_add_path "$visum_os"
            printf 'Visum %s is already up to date.\n' "$visum_installed_ver"
            return 0
        fi
        if [ "$visum_cmp" -gt 0 ]; then
            printf 'Error: installed Visum (%s) is newer than %s; not downgrading.\n' "$visum_installed_ver" "$visum_target_ver" >&2
            return 1
        fi
    fi

    printf 'Downloading Visum (%s)...\n' "$visum_file"
    if ! curl -fsSL "$visum_base/SHA256SUMS.txt" -o "$visum_tmp/SHA256SUMS.txt"; then
        printf 'Error: could not download SHA256SUMS.txt from %s.\n' "$visum_base" >&2
        return 1
    fi
    if ! curl -fsSL "$visum_base/$visum_file" -o "$visum_tmp/$visum_file"; then
        printf 'Error: could not download %s from %s.\n' "$visum_file" "$visum_base" >&2
        return 1
    fi

    visum_want_hash=$(awk -v f="$visum_file" '$2 == f && $1 ~ /^[0-9a-fA-F]{64}$/ { print tolower($1); exit }' "$visum_tmp/SHA256SUMS.txt")
    if [ -z "$visum_want_hash" ]; then
        printf 'Error: checksum for %s not found in SHA256SUMS.txt. Nothing was changed.\n' "$visum_file" >&2
        return 1
    fi

    if command -v sha256sum >/dev/null 2>&1; then
        visum_got_hash=$(sha256sum "$visum_tmp/$visum_file" | awk '{ print tolower($1) }')
    elif command -v shasum >/dev/null 2>&1; then
        visum_got_hash=$(shasum -a 256 "$visum_tmp/$visum_file" | awk '{ print tolower($1) }')
    else
        printf '%s\n' "Error: no SHA-256 tool found (sha256sum or shasum). Nothing was changed." >&2
        return 1
    fi

    if [ "$visum_got_hash" != "$visum_want_hash" ]; then
        printf 'Error: checksum mismatch for %s. The download may be corrupted. Nothing was changed.\n' "$visum_file" >&2
        return 1
    fi

    chmod 755 "$visum_tmp/$visum_file"

    if [ -n "$visum_installed_ver" ] && [ -z "$visum_target_ver" ]; then
        visum_new_out=$("$visum_tmp/$visum_file" --version 2>/dev/null || true)
        visum_target_ver=${visum_new_out#visum }
        if visum_is_stable_semver "$visum_target_ver"; then
            visum_cmp=$(visum_semver_cmp "$visum_installed_ver" "$visum_target_ver")
            if [ "$visum_cmp" -eq 0 ]; then
                visum_add_path "$visum_os"
                printf 'Visum %s is already up to date.\n' "$visum_installed_ver"
                return 0
            fi
            if [ "$visum_cmp" -gt 0 ]; then
                printf 'Error: installed Visum (%s) is newer than %s; not downgrading.\n' "$visum_installed_ver" "$visum_target_ver" >&2
                return 1
            fi
        fi
    fi

    if [ -n "$visum_installed_ver" ]; then
        visum_db=$(visum_resolve_db)
        if [ -f "$visum_db" ]; then
            printf '%s\n' "Backing up existing database before updating..."
            if ! "$visum_target" backup >/dev/null; then
                printf '%s\n' "Error: database backup failed. Visum was not replaced." >&2
                return 1
            fi
        else
            printf 'No database found at %s: nothing to back up.\n' "$visum_db"
        fi
    fi

    mkdir -p "$visum_bin_dir"
    visum_staged="${visum_bin_dir}/.visum.new.$$"
    if ! cp "$visum_tmp/$visum_file" "$visum_staged"; then
        rm -f "$visum_staged"
        printf 'Error: could not write to %s.\n' "$visum_bin_dir" >&2
        return 1
    fi
    chmod 755 "$visum_staged"
    if ! mv -f "$visum_staged" "$visum_target"; then
        rm -f "$visum_staged"
        printf 'Error: could not replace %s.\n' "$visum_target" >&2
        return 1
    fi
    visum_staged=""

    visum_add_path "$visum_os"

    visum_final_ver=$("$visum_target" --version 2>/dev/null || printf 'visum %s' "$visum_target_ver")
    printf '\nInstalled %s to %s.\n' "$visum_final_ver" "$visum_target"

    # Dry run only: the owner decides when the configuration file is rewritten. A 1.x binary has no such command.
    # The socket refuses `config`, and `config migrate` every client key: run both without them.
    if (unset VISUM_CLIENT_KEY VISUM_SOCKET; "$visum_target" config --help >/dev/null 2>&1); then
        visum_migrate_rc=0
        visum_migrate_out=$(unset VISUM_CLIENT_KEY VISUM_SOCKET; "$visum_target" config migrate 2>&1) || visum_migrate_rc=$?
        if [ "$visum_migrate_rc" -ne 0 ]; then
            printf '\n%s\n' "$visum_migrate_out"
        else
            case "$visum_migrate_out" in
                *"config migrate --write"*)
                    printf '\n%s\n' "$visum_migrate_out"
                    printf '\n%s\n' "Your configuration file uses former names, and Visum refuses it until it is converted. Run:"
                    printf '  %s config migrate --write\n' "$visum_target"
                    return 0
                    ;;
            esac
        fi
    fi
    printf '\n%s\n' "Next: open a new terminal, then tell your AI agent:"
    # shellcheck disable=SC2016
    printf '%s\n' '  "Visum is installed. Run `visum welcome` and help me set it up."'
    printf '%s\n' "Or look around with invented data:"
    printf '%s\n' "  visum demo"
}

visum_cleanup() {
    rm -rf "${visum_tmp:-}" "${visum_staged:-}"
}

visum_is_stable_semver() {
    printf '%s\n' "$1" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'
}

visum_semver_cmp() {
    awk -v a="$1" -v b="$2" 'BEGIN {
        split(a, pa, "."); split(b, pb, ".");
        for (i = 1; i <= 3; i++) {
            va = pa[i] + 0; vb = pb[i] + 0;
            if (va < vb) { print -1; exit }
            if (va > vb) { print 1; exit }
        }
        print 0
    }'
}

visum_resolve_db() {
    if [ -n "${ASSISTANT_DB:-}" ]; then
        printf '%s\n' "$ASSISTANT_DB"
        return 0
    fi
    visum_conf="${ASSISTANT_CONF:-${HOME}/.config/assistant/assistant.ini}"
    if [ -f "$visum_conf" ]; then
        # [base] chemin too: the file of an installation being upgraded is not converted yet.
        # Same reading as Visum: `=` or `:`, option names in any case, an indented line continues the one above.
        visum_ini_db=$(awk '
            function trim(s) { sub(/^[ \t\r]+/, "", s); sub(/[ \t\r]+$/, "", s); return s }
            {
                line = trim($0)
                if (line == "" || line ~ /^[#;]/) next
                if (line ~ /^\[/) {
                    section = trim(substr(line, 2, length(line) - 2))
                    in_db = (section == "database" || section == "base")
                    next
                }
                if (!in_db || $0 ~ /^[ \t]/ || !match(line, /[=:]/)) next
                key = tolower(trim(substr(line, 1, RSTART - 1)))
                if (key != "path" && key != "chemin") next
                value = trim(substr(line, RSTART + 1))
                if (value != "") { print value; exit }
            }
        ' "$visum_conf" 2>/dev/null || true)
        if [ -n "$visum_ini_db" ]; then
            # shellcheck disable=SC2088
            case "$visum_ini_db" in
                "~/"*) printf '%s/%s\n' "$HOME" "${visum_ini_db#"~/"}" ;;
                *)     printf '%s\n' "$visum_ini_db" ;;
            esac
            return 0
        fi
    fi
    printf '%s/.local/state/assistant/assistant.db\n' "$HOME"
}

visum_ensure_rc_path() {
    visum_rc="${HOME}/$1"
    # shellcheck disable=SC2016
    visum_line='export PATH="$HOME/.local/bin:$PATH" # added by visum installer'
    if [ ! -f "$visum_rc" ] || ! grep -qs '\.local/bin' "$visum_rc"; then
        if [ -n "$(tail -c 1 "$visum_rc" 2>/dev/null)" ]; then
            printf '\n' >> "$visum_rc"
        fi
        printf '%s\n' "$visum_line" >> "$visum_rc"
    fi
}

visum_add_path() {
    if [ "$1" = "Darwin" ]; then
        visum_ensure_rc_path ".zprofile"
        if [ -f "${HOME}/.bash_profile" ]; then
            visum_ensure_rc_path ".bash_profile"
        fi
    else
        visum_ensure_rc_path ".bashrc"
        visum_ensure_rc_path ".profile"
        # A login bash reads only the first of these that exists, and .profile comes last.
        if [ -f "${HOME}/.bash_profile" ]; then
            visum_ensure_rc_path ".bash_profile"
        elif [ -f "${HOME}/.bash_login" ]; then
            visum_ensure_rc_path ".bash_login"
        fi
        visum_shell="${SHELL:-}"
        if [ -f "${HOME}/.zprofile" ] || [ "${visum_shell##*/}" = "zsh" ]; then
            visum_ensure_rc_path ".zprofile"
        fi
    fi
}

visum_do_uninstall() {
    visum_bin="$1"
    if [ -e "$visum_bin" ] || [ -L "$visum_bin" ]; then
        rm -f "$visum_bin"
        printf 'Removed %s.\n' "$visum_bin"
    else
        printf 'Visum is not installed at %s.\n' "$visum_bin"
    fi

    for visum_rc in "${HOME}/.zprofile" "${HOME}/.bashrc" "${HOME}/.profile" "${HOME}/.bash_profile" "${HOME}/.bash_login"; do
        if [ -f "$visum_rc" ] && grep -qs '# added by visum installer' "$visum_rc"; then
            visum_rc_tmp=$(mktemp)
            awk '!/# added by visum installer/' "$visum_rc" > "$visum_rc_tmp"
            cat "$visum_rc_tmp" > "$visum_rc"
            rm -f "$visum_rc_tmp"
        fi
    done

    printf '\n%s\n' "If you enabled scheduled collection, disable those tasks first:"
    printf '%s\n' "  https://github.com/human-in-command/visum/blob/main/docs/guides/INSTALL.md#6-first-collection-then-scheduling"
    printf '\n%s\n' "Your data was not touched:"
    printf '  Settings: %s\n' "${HOME}/.config/assistant/"
    printf '  Database and backups: %s\n' "${HOME}/.local/state/assistant/"
    printf '%s\n' "Open a new terminal for PATH changes to take effect."
}

main "$@"

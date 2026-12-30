#!/bin/sh
# Copies the systemd user units into ~/.config/systemd/user/ and reloads systemd.
# ENABLES AND STARTS NOTHING. The units run %h/.local/bin/visum: put the `visum` executable there first
# (release binary renamed to `visum`).
# Then: systemctl --user enable --now assistant-collecte.timer assistant-teams.timer assistant-sauvegarde.timer assistant-sante.timer
set -eu
here=$(dirname "$(readlink -f "$0")")
target="$HOME/.config/systemd/user"
mkdir -p "$target"
if [ ! -x "$HOME/.local/bin/visum" ]; then
    echo "warning: $HOME/.local/bin/visum not found or not executable; the units will fail until it exists" >&2
fi
for u in assistant-collecte.service assistant-collecte.timer assistant-teams.service assistant-teams.timer assistant-sauvegarde.service assistant-sauvegarde.timer assistant-sante.service assistant-sante.timer; do
    cp "$here/$u" "$target/$u"
    echo "copied: $target/$u"
done
systemctl --user daemon-reload
echo "units copied and systemd reloaded; nothing enabled or started."
# Without lingering, user timers stop when the last session closes. Printed only: the owner decides.
echo 'note: on a server without a permanently open session, run: loginctl enable-linger "$USER"'

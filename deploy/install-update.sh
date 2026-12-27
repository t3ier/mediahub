#!/usr/bin/env bash
# À lancer une fois en root sur le serveur, depuis le dossier deploy/ : active la mise à jour depuis l'interface.
#
#   sudo ./install-update.sh proprietaire/depot
#
# Pour un dépôt privé, ajouter ensuite GITHUB_TOKEN=... dans /etc/mediahub/update.env (voir le README).
set -euo pipefail
repo="${1:?usage : install-update.sh proprietaire/depot}"
here="$(cd "$(dirname "$0")" && pwd)"
[ "$(id -u)" = 0 ] || { echo "à exécuter en root" >&2; exit 1; }
command -v jq >/dev/null || { echo "installer jq d'abord" >&2; exit 1; }
install -d -m 755 /opt/mediahub /var/lib/mediahub-update
install -m 755 "$here/update.sh" /opt/mediahub/update.sh
install -m 644 "$here/mediahub-update.service" "$here/mediahub-update.path" /etc/systemd/system/
if [ ! -e /etc/mediahub/update.env ]; then
  (umask 077; printf 'GITHUB_REPO=%s\n' "$repo" >/etc/mediahub/update.env)
fi
systemctl daemon-reload
systemctl enable --now mediahub-update.path
echo "Mise à jour depuis l'interface activée pour $repo."

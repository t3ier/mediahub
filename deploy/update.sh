#!/usr/bin/env bash
# Mise à jour de mediahub depuis une release GitHub, avec retour arrière automatique.
# Lancé par mediahub-update.service (bouton « Mise à jour » des Réglages), ou à la main en root :
#
#   update.sh [tag]      installe le tag (défaut : dernière release)
#
# Prérequis : curl, jq, sha256sum, systemd. Fichier /etc/mediahub/update.env (root, mode 600) :
#   GITHUB_REPO=proprietaire/depot
#   GITHUB_TOKEN=github_pat_...     # seulement si le dépôt est privé : « Contents: read » sur ce seul dépôt
set -euo pipefail

ENV_FILE="${MEDIAHUB_UPDATE_ENV:-/etc/mediahub/update.env}"
BASE="${MEDIAHUB_BASE:-/opt/mediahub}"
CONFIG="${MEDIAHUB_CONFIG:-/etc/mediahub/config.yaml}"
DATA="${MEDIAHUB_DATA:-/var/lib/mediahub}"
STATE_DIR="${MEDIAHUB_STATE:-/var/lib/mediahub-update}"
SERVICE="${MEDIAHUB_SERVICE:-mediahub}"
HEALTH_URL="${HEALTH_URL:-http://127.0.0.1:8080/healthz}"
API="${MEDIAHUB_API:-https://api.github.com}"
ASSET="mediahub_linux_amd64"

tag=""
fini=1
status() { # état message — lu par mediahub pour l'afficher
  mkdir -p "$STATE_DIR"
  jq -n --arg s "$1" --arg t "$tag" --arg m "$2" --arg at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
    '{state:$s,tag:$t,message:$m,at:$at}' >"$STATE_DIR/status.json.new"
  chmod 0644 "$STATE_DIR/status.json.new"
  mv -f "$STATE_DIR/status.json.new" "$STATE_DIR/status.json"
}
die() { echo "ERREUR: $*" >&2; fini=1; status failed "$*"; exit 1; }

[ "$(id -u)" = 0 ] || { echo "à exécuter en root" >&2; exit 1; }
# La demande est retirée d'abord : sinon l'unité .path relancerait le service en boucle.
rm -f -- "$DATA/update.request"
for c in curl jq sha256sum systemctl runuser; do command -v "$c" >/dev/null || { echo "commande requise absente : $c" >&2; exit 1; }; done
tag="${1:-}"
fini=0
# Toute sortie sans conclusion (erreur imprévue, délai dépassé) laisse un échec, jamais « en cours ».
trap '[ "$fini" = 1 ] || status failed "mise à jour interrompue (journalctl -u mediahub-update)"' EXIT
trap 'exit 1' TERM INT
status running "Téléchargement"
[ -r "$ENV_FILE" ] || die "fichier $ENV_FILE introuvable"
[ "$(stat -c %a "$ENV_FILE")" = "600" ] || die "$ENV_FILE doit être en mode 600"
# shellcheck disable=SC1090
. "$ENV_FILE"
[ -n "${GITHUB_REPO:-}" ] || die "GITHUB_REPO manquant dans $ENV_FILE"

auth=()
[ -z "${GITHUB_TOKEN:-}" ] || auth=(-H "Authorization: Bearer $GITHUB_TOKEN")
api() { curl -fsS -m 60 ${auth[@]+"${auth[@]}"} -H "Accept: application/vnd.github+json" "$@"; }
download() { # id destination
  curl -fsSL -m 300 ${auth[@]+"${auth[@]}"} -H "Accept: application/octet-stream" -o "$2" "$API/repos/$GITHUB_REPO/releases/assets/$1"
}
health() { curl -fsS -m 2 "$HEALTH_URL" 2>/dev/null | jq -r .version 2>/dev/null || true; }
wait_version() { # version attendue
  for _ in $(seq 1 45); do
    [ "$(health)" = "$1" ] && return 0
    sleep 1
  done
  return 1
}

if [ -n "$tag" ]; then
  rel="$(api "$API/repos/$GITHUB_REPO/releases/tags/$tag")" || die "release $tag introuvable (jeton expiré ou tag inconnu ?)"
else
  rel="$(api "$API/repos/$GITHUB_REPO/releases/latest")" || die "impossible de lire la dernière release (jeton expiré ?)"
  tag="$(jq -r .tag_name <<<"$rel")"
fi
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "tag inattendu : $tag"

user="$(systemctl show -p User --value "$SERVICE")"
user="${user:-root}"
as_service() { runuser -u "$user" -- "$@"; }
current_bin="$BASE/current/mediahub"
prev="$(readlink -f "$BASE/current" 2>/dev/null || true)"
prev_version="$(health)"
if [ "$prev_version" = "$tag" ]; then fini=1; status ok "Déjà à jour"; exit 0; fi

dir="$BASE/releases/$tag"
mkdir -p "$dir"
chmod 0755 "$dir"
bin_id="$(jq -r --arg n "$ASSET" '.assets[]|select(.name==$n)|.id' <<<"$rel")"
sum_id="$(jq -r '.assets[]|select(.name=="SHA256SUMS")|.id' <<<"$rel")"
[ -n "$bin_id" ] && [ -n "$sum_id" ] || die "la release $tag ne contient pas $ASSET et SHA256SUMS"
download "$bin_id" "$dir/$ASSET" || die "téléchargement du binaire impossible"
download "$sum_id" "$dir/SHA256SUMS" || die "téléchargement de la somme de contrôle impossible"
( cd "$dir" && sha256sum --check --ignore-missing SHA256SUMS ) || { rm -rf -- "$dir"; die "somme de contrôle invalide : téléchargement supprimé"; }
mv -f "$dir/$ASSET" "$dir/mediahub"
chmod 0755 "$dir/mediahub"
[ "$(as_service "$dir/mediahub" version)" = "$tag" ] || die "le binaire annonce une autre version que $tag"

status running "Sauvegarde de la base"
backup_note=""
if [ -x "$current_bin" ]; then
  backup_note="$(as_service "$current_bin" backup --config "$CONFIG")" || die "sauvegarde impossible : mise à jour annulée"
  echo "$backup_note"
fi

status running "Installation"
ln -sfn "$dir" "$BASE/current.new" && mv -Tf "$BASE/current.new" "$BASE/current"
systemctl restart "$SERVICE" || true
if wait_version "$tag"; then
  fini=1
  status ok "Mise à jour réussie"
  echo "Mise à jour réussie : $tag"
  # garde cette version et les deux précédentes
  ls -1dt "$BASE"/releases/*/ | grep -vF "/$tag/" | tail -n +3 | xargs -r -d "\n" rm -rf -- || true
  exit 0
fi

echo "Le service ne répond pas après la mise à jour : retour arrière." >&2
if [ -n "$prev" ] && [ -d "$prev" ]; then
  ln -sfn "$prev" "$BASE/current.new" && mv -Tf "$BASE/current.new" "$BASE/current"
  systemctl restart "$SERVICE" || true
  wait_version "$prev_version" || die "$tag ne démarre pas, et l'ancienne version ne répond pas non plus (journalctl -u $SERVICE)"
fi
die "$tag ne démarre pas : version précédente rétablie (sauvegarde : ${backup_note:-aucune})"

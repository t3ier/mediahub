# Installer mediahub

mediahub est un seul binaire Linux (amd64), sans dépendance à l'exécution. Il lui faut :

- **qBittorrent** (interface web activée) pour télécharger ;
- des **indexeurs** Torznab (directement, ou à travers Prowlarr) et, si besoin, Nyaa ;
- une clé d'API **TMDB** (v3) pour les fiches, les affiches et les épisodes ;
- `mediainfo` pour lire les fichiers importés, et `cwebp` pour les affiches (facultatif).

## 1. Compte, dossiers, binaire

mediahub doit tourner sous le même utilisateur que qBittorrent et que les fichiers de la bibliothèque
(les imports se font par liens physiques). Téléchargements et bibliothèque doivent être sur le même disque.

```bash
useradd --system --home /var/lib/mediahub --shell /usr/sbin/nologin mediahub
install -d -o mediahub -g mediahub /var/backups/mediahub
install -D -m 755 mediahub_linux_amd64 /opt/mediahub/releases/v1/mediahub
ln -sfn /opt/mediahub/releases/v1 /opt/mediahub/current
```

## 2. Configuration et secrets

```bash
install -D -m 640 -o root -g mediahub deploy/config.example.yaml /etc/mediahub/config.yaml
install -m 644 deploy/mediahub.service /etc/systemd/system/mediahub.service
```

Les secrets vont chacun dans un fichier à part (mode 600, root), transmis par `LoadCredential=` dans l'unité systemd :
mot de passe de qBittorrent, clé TMDB (ou plus tard dans Réglages → Clé TMDB), clé Prowlarr, adresse du webhook Discord. Dans l'unité, adapter aussi
`User=`, `Group=` et `ReadWritePaths=` (le point de montage de la bibliothèque).

## 3. Premier démarrage

```bash
sudo -u mediahub /opt/mediahub/current/mediahub set-password --config /etc/mediahub/config.yaml --user admin
systemctl daemon-reload && systemctl enable --now mediahub
curl -s localhost:8080/healthz
```

Puis, dans l'interface : Réglages → Dossiers racines, Indexeurs, Profils de qualité. Tant que `automation.mode` et
`automation.import_mode` ne sont pas à `live`, rien n'est envoyé à qBittorrent ni écrit dans la bibliothèque.
En `live`, les téléchargements automatiques attendent encore la case « Rechercher automatiquement les éléments
suivis de la bibliothèque » des Réglages.

## 4. Mettre à jour

### Depuis l'interface (recommandé)

Chaque étiquette `vX.Y.Z` poussée sur GitHub produit une release (binaire et somme de contrôle). mediahub la cherche
toutes les heures (tâche « Recherche de mise à jour »), prévient sur Discord une fois par version, et l'installe depuis
**Réglages → Mise à jour**. Le service sauvegarde la base, bascule, vérifie la version annoncée et revient en arrière
si elle ne répond pas.

À faire une fois sur le serveur, depuis le dossier `deploy/` du dépôt :

```bash
sudo ./install-update.sh proprietaire/depot
```

Dépôt privé seulement : créer sur GitHub un jeton « fine-grained », droit **Contents : Read**, limité à ce dépôt, puis
le placer aux deux endroits (lecture par l'application et par le service d'installation) :

```bash
sudo sh -c 'umask 077; cat > /etc/mediahub/github.token'          # coller le jeton, Entrée, Ctrl+D
sudo sh -c 'printf "GITHUB_TOKEN=%s\n" "$(cat /etc/mediahub/github.token)" >> /etc/mediahub/update.env'
```

puis dans l'unité `mediahub.service` : `LoadCredential=github:/etc/mediahub/github.token`, et dans `config.yaml` :

```yaml
update:
  token_file: ${CREDENTIALS_DIRECTORY}/github
```

### À la main

Installer le binaire dans `/opt/mediahub/releases/<version>/`, basculer le lien `current`, redémarrer, vérifier
`/healthz`. En cas de souci, remettre le lien sur la version précédente.

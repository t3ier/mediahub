# mediahub

Gestion de films et de séries auto-hébergée, en un seul binaire Go : bibliothèque, calendrier, recherche dans des
indexeurs Torznab, téléchargement par qBittorrent, import et renommage, notifications Discord. Interface en français,
pensée pour le téléphone.

- [Installation et mise à jour](docs/INSTALL.md)
- [Charte graphique](docs/CHARTE-GRAPHIQUE.md)

```bash
go test ./...
go build ./cmd/mediahub
```

Publier une version : `git tag v1.2.3 && git push origin v1.2.3`.

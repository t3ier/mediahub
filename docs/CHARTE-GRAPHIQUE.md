# Charte graphique et technique de l'interface mediahub

Version du 27/12/2026. Ce document est **la** référence : il décrit l'état réel de l'interface, pas son historique. Une règle qui change se corrige à sa place, on n'ajoute pas de section « révision ». Ce qu'une machine peut vérifier l'est par `go test ./internal/web` (§10).

L'interface s'inspire de Netflix, en clair comme en sombre : l'image d'abord (grandes images de fond, grilles et rangées d'affiches), fonds neutres, angles presque droits, une seule couleur de marque (le rouge), peu de texte. Elle garde les règles de lisibilité et de toucher d'iOS. L'inspiration s'arrête au style : ni nom, ni logo, ni police de Netflix.

Pour ajouter une page ou un composant : partir d'une page existante et n'utiliser que les classes et jetons existants. S'il manque quelque chose, créer d'abord le jeton (`tokens.css`), puis le composant (`components.css`).

## 1. Principes

1. **L'image d'abord** : affiches et images de fond portent les écrans ; le texte se limite à ce qui sert à décider. La couleur n'apparaît que pour une raison : un état (vert, orange, rouge, bleu) ou la marque. Ce qui se touche est à l'encre du thème.
2. **Un seul endroit pour décider** : toute couleur, taille, longueur, durée ou ombre est un jeton de `static/css/tokens.css`. Aucune valeur en dur dans un composant ou un gabarit, aucun style en ligne, aucun `.style.` en JavaScript.
3. **Téléphone d'abord** : la mise en page de base est celle du téléphone ; les écrans plus larges l'enrichissent.
4. **Rendu serveur, JavaScript en amélioration** : les pages fonctionnent sans JavaScript ; un script sans dépendance ajoute le confort.
5. **Rapide par construction** : peu d'octets, peu de requêtes, rien de bloquant.

## 2. Typographie

**Police** : celle du système (`-apple-system`, soit SF Pro sur les appareils Apple), *Geist* ailleurs. Chasse fixe (noms de release, chemins, journaux) : SF Mono, sinon *Geist Mono*. Les deux fichiers Geist sont auto-hébergés en WOFF2, `font-display: swap`.

| Style d'Apple | Jeton | Téléphone | Ordinateur | ≥ 1280 px | navigation en haut |
|---|---|---|---|---|
| Grand titre | `--texte-xxl` | 34 px | 28 px | titre de la page (téléphone), titre d'une fiche |
| Titre 3 | `--texte-xl` | 22 px | 20 px | titre de section |
| Titre de carte | `--texte-l` | 17 px | 17 px | titre d'une carte, d'un réglage |
| Corps | `--texte-corps` | 17 px | 14 px | texte courant |
| Sous-titre | `--texte-m` | 15 px | 14 px | information secondaire |
| Note | `--texte-s` | 13 px | 13 px | descriptions, boutons compacts, tableaux |
| Légende | `--texte-xs` | 12 px | 12 px | pastilles, intertitres |
| Onglet | `--texte-onglet` | 11 px | 11 px | nom d'un onglet de la barre du bas |

Graisses 400, 500 et 600 ; grands titres et titres de section en 700, avec un crénage resserré. Un champ de saisie fait au moins 16 px sur un écran tactile (sinon iOS zoome).

## 3. Couleurs et formes

Trois couches : **palette** (`--p-…`, jamais utilisée par un composant) → **sémantiques** → composants. Le thème suit le système (une seule définition par jeton avec `light-dark()`) ; le bouton de bascule force `data-theme`.

- **Fonds** : blanc et surfaces gris très clair `#f3f3f3` en clair ; noir charbon `#141414` et surfaces `#1f1f1f` en sombre.
- **Contrôles neutres** : boutons, liens, onglet courant, cases et compteurs sont à l'encre du thème (`--accent` = noir en clair, blanc en sombre). Le bouton principal est un fond encre avec texte inverse (`--sur-accent`). Un lien dans une phrase est souligné.
- **Rouge de la marque** (`--marque`, `#e50914`) : uniquement le logo, les barres de progression, l'onglet courant sur ordinateur et le contour de focus. **Pas de dégradé** de couleur ; les seuls dégradés sont les voiles posés sur les images. Le graphique de charge a ses trois couleurs de série (`--serie-1` à `--serie-3`), validées pour le daltonisme.
- **Suppression** : `--fond-danger` reste foncé dans les deux thèmes, avec un texte blanc (`--sur-danger`).
- **États**, un sens chacun, jamais décoratifs : vert = présent ou réussi, orange = manquant ou attention, rouge = échec ou suppression, bleu = information. L'interrupteur allumé est rouge de la marque.
- **Contraste** WCAG AA : 4,5:1 pour tout texte, 3:1 pour le contour d'un champ (vérifié par test dans les deux thèmes).
- **Rayons** : angles presque droits : 3 (`--rayon-s`), 4 (`--rayon-m` : boutons, champs, affiches), 6 (`--rayon-l` : cartes), 8 px (`--rayon-xl`). Le rond (`--rayon-rond`) reste aux interrupteurs, barres de progression et compteurs. Aucun bouton n'a d'ombre.
- **Ombres** : seulement sur ce qui flotte (listes ouvertes, fenêtres). Une carte n'a ni cadre ni ombre : sa teinte la détache.
- **Texte sur une image** : toujours blanc (`--sur-image`) sur un voile sombre (`--voile-image`), dans les deux thèmes.
- **Espacement** : grille de 4 px, `--e1`…`--e8` (4, 8, 12, 16, 24, 32, 48, 64). Marge de page 16 px sur téléphone, 24 px au-delà.
- **Mouvement** : 120, 200 et 320 ms (changement d’onglet : 420 et 450 ms, voir « Mouvements ») ; `prefers-reduced-motion` respecté.

## 4. Espacement et alignement

1. **Aucun élément ne porte de marge.** L'écart est décidé par le conteneur, avec `gap`.
2. **Tout conteneur est un flex ou une grille avec un `gap` de l'échelle.** Le sélecteur « `> * + *` » est interdit.
3. **Marges tolérées** : `var(--e0)`, `auto`, et les rares cas où `gap` est impossible, avec le commentaire `/* exception : raison */` sur la ligne.
4. **Pas de `!important`** (hors `[hidden]` et mouvement réduit).
5. **Pas de cadre dans un cadre** : un seul conteneur par groupe (pas de carte dans une fenêtre, pas de second cercle autour d'un numéro d'étape).
6. **Texte trop long** : rogné par `text-overflow: ellipsis`, avec le texte complet en `title`. Ce qui doit se lire en entier passe à la ligne (`coupe`).
7. **Aucun défilement horizontal** de la page. Seules exceptions : une rangée d'onglets (`.defile-x`) les rangées d'affiches et le carrousel de l'accueil.

## 5. Boutons et contrôles

- **Trois niveaux** : *plein* (encre) pour l'action principale, une seule par groupe ; *gris* (`btn-secondaire` : fond gris, texte encre) pour les autres ; « Annuler » compris ; *simple* (`btn-discret`) pour les symboles seuls. Une suppression est en rouge (`btn-danger` plein, ou teinté avec `texte-danger`).
- **Libellé de bouton** : 15 px demi-gras sur téléphone, 13 px pour un bouton compact.
- **Un bouton d'action porte un symbole et un texte** (`{{icon "x"}}Verbe`). Exceptions : « Annuler » (texte seul) ; les listes « Filtrer », « Trier » et les `select` (texte seul) ; fermer, retour et actions d'une ligne de tableau sur grand écran (symbole seul, avec `title` et `aria-label`).
- **Libellé d'action** : un verbe à l'infinitif. Quand le long ne tient pas, un libellé court distinct (`libelle-court`, `data-court`) est permis : un mot entier, jamais une abréviation, le libellé complet restant en `title`.
- **Pieds de fenêtre** : toujours visibles. Sur téléphone les boutons se partagent la largeur ; « Annuler », « Précédent » et « Suivant » ou « Enregistrer » tiennent sur une seule ligne. Le bouton dit « Enregistrer », sans répéter quoi.
- **Listes** (`select`, `details.menu-tri`) : grises, à la largeur de leur contenu ; la place de la flèche est réservée sur chaque choix de tri. Une liste ouverte reste entière à l'écran. Les menus se ferment au clic ailleurs et à Échap.
- **Voir tout** : quand une carte ne montre qu'un extrait, le lien « Voir tout » (simple, chevron) est à droite de son titre, sur la même ligne. Jamais de bouton sous la liste.
- **Cibles** ≥ 44 px sur téléphone et écran tactile ; contour de focus au clavier seulement (`--contour`, visible après la touche Tab, retiré au premier appui) ; jamais de `outline: none`.
- **Appui** : tout élément touchable change de fond à l'appui, avec des angles arrondis qui débordent un peu du contenu.
- **Icônes** : un seul sprite SVG (`img/icones.svg`, tracés Lucide), en `currentColor`. Zéro emoji. Tout symbole seul a un `title`.
- **Infobulles** : au survol et au clavier seulement, jamais au doigt, sauf le détail d'un score, qui s'ouvre et se referme au toucher. Aucune information indispensable n'en dépend.

## 6. Composants

- **Carte** (`.card`) : un groupe, surface unie sans cadre. Une tuile (`.tuile`) a un en-tête sur une ligne (icône et titre).
- **Listes et tableaux** : en-tête discret, **aucun trait entre les lignes** : c'est l'espace qui sépare (ligne d'au moins 44 px). Sur téléphone, une même hiérarchie partout : titre au corps, information au sous-titre, date et détail en note. Le titre d'une ligne est à la couleur du texte (c'est la ligne qui se touche). Sous 640 px, `table.stack` devient des lignes empilées avec leurs boutons gris en bas ; un état ou un interrupteur reste à droite du nom (`table-statut`) ; sous un titre à affiche, le texte s'aligne sur le titre (`avec-affiche`). Une longue liste (`table-ronde` : formats, épisodes, saisons) garde une ligne par élément, actions rondes à droite.
- **Tableaux jumeaux** d'une page : `table-alignee` et mêmes largeurs de colonne.
- **Affiches** (`.affiches`, `.affiche`) : grille (Médias) ou rangée qui défile (accueil). Format 2:3, titre et une ligne de détail dessous (la valeur sur laquelle on trie) ; une pastille seulement si un fichier manque ou arrive. Sans affiche, un fond neutre. Au survol, l'affiche grossit légèrement.
- **Image de tête** (`.heros`) : accueil et fiche, à fond perdu. Titre **en haut à gauche** (`--texte-xl`) sur un voile sombre, bouton en bas sur un second voile, dans les deux thèmes. Sans image de fond, la fiche montre l'affiche centrée.
- **Carrousel** (accueil) : six images au plus (prochaines sorties puis bibliothèque), défilement au doigt, points pour choisir, avance seul toutes les 7 secondes jusqu'au premier toucher ; immobile si les animations sont réduites.
- **Sélection multiple** (bibliothèque) : pas de bouton « Sélectionner ». À la souris, la case apparaît en haut à gauche de l'affiche survolée ; au doigt, un appui long sélectionne, puis toucher une affiche la coche. Les actions tiennent dans une **capsule flottante** en bas (au-dessus de la barre d'onglets) : fermer, compte, puis trois boutons ronds : tout sélectionner (plein quand tout est coché), rechercher, supprimer. Tout sélectionner porte aussi sur les titres pas encore affichés. La suppression demande « Êtes-vous sûr ? », sans rien à saisir.
- **Peu de texte** : pas de paragraphe d'introduction sous un titre, ni d'aide qui répète le libellé. Les Réglages sont une liste par groupe (Téléchargements, Bibliothèque, Système) : une ligne par réglage, icône, nom, puis chevron, interrupteur ou bouton, sans description ni trait de séparation.
- **Page ou fenêtre** : tout ce qui se modifie s'ouvre en fenêtre venant du bas (profil, format, « Fichiers », « Import manuel », tâche, indexeur), comme les actions courtes (dupliquer, supprimer, confirmer, résoudre) et la recherche de releases, dont les résultats arrivent au fur et à mesure. Après une erreur, la fenêtre se rouvre.
- **Boutons sur téléphone** : rectangulaires dès qu'ils portent un libellé ; ronds seulement sans texte.
- **Fiche** : image de tête ; actions (sur téléphone, parts égales avec symbole au-dessus) ; résumé ; qualité, voix et sous-titres en pastilles. « Réglages » (entre « Fichiers » et « Supprimer ») ouvre les mêmes champs que l'ajout, remplis : profil, dossier racine, type, épisodes surveillés. Pas de volet « Détails ». « Rechercher » propose « Automatique » ou « Interactive », pour un film comme pour une série entière.
- **Téléchargement arrêté** (quarantaine ou échec) : un bouton « Résoudre » dans la file ouvre la raison, les fichiers reçus et les choix (importer les épisodes reconnus, chercher une autre version, réessayer, retirer).
- **Téléchargements** : la barre de progression suffit, ni pourcentage, ni débit, ni temps restant. Épisode au format S01E01, à droite du titre. Sans téléchargement, la carte le dit.
- **Cases à cocher** : angles de 4 px ; un rond se lit comme un bouton radio.
- **Fenêtres** : `.fenetre-tete / -corps / -pied` ; sur téléphone, une feuille qui monte du bas et se referme vers le bas, 80 % de l'écran au plus ; elle ne suit jamais le glissement de la page. Un formulaire long est découpé en trois ou quatre étapes. Une confirmation reprend le verbe de l'action.
- **Fichiers** : le chemin du dossier, puis le renommage, chaque fichier dans une vignette « Avant » puis « Après » et le bouton « Renommer » juste dessous ; la liste des fichiers, avec qualité, score et taille en pastilles. Le changement de dossier se fait dans « Réglages ».
- **Recherche interactive** : acceptées d'abord, dans l'ordre où le téléchargement automatique les choisirait (définition, écart de score du profil, score, source, priorité) ; la première porte la pastille « Choix du moteur ». Puis les rejetées, au meilleur score. Sur téléphone, une vignette par release : le nom sur deux lignes au plus et le bouton rond à droite, puis des pastilles jamais coupées (qualité, taille, seeders, indexeur, score, motifs), sans l'âge.
- **Dossiers racines** : communs à tous les types de média. Chacun porte sa numérotation des séries (TMDB ou TheTVDB) : badge dans la liste, choix avec le conseil écrit dans chaque option, dans les fenêtres d'ajout et de modification. Une série peut avoir la sienne, dans ses réglages.

## 7. Mise en page et navigation

| Écran | Largeur | Disposition |
|---|---|---|
| Téléphone | < 640 px | une colonne, barre d'onglets en bas |
| Tablette | 640–1279 px | navigation en haut ; sous 1024 px les colonnes secondaires s'effacent (`.cache-etroit`) |
| Ordinateur | ≥ 1280 px | navigation latérale avec libellés |

- **Navigation** : Accueil, Médias, Agenda, Activité, Réglages. L'ajout d'un média passe par la recherche.
- **Barre d'onglets (téléphone)** : pleine largeur, collée en bas, unie, avec une ligne fine au-dessus ; l'onglet courant est à l'encre et en gras, avec un trait rouge au bord de la barre ; les autres en gris. Jamais de fond derrière un onglet, même à l'appui.
- **Barre du haut (à partir de 640 px)** : logo, liens en texte, recherche à droite ; l'onglet courant est souligné en rouge.
- **Recherche** : sur téléphone, à côté du logo, collée au défilement.
- **Repères** : pas de titre de page en haut, la barre de navigation dit où l'on est. Un bouton de retour sur les sous-pages au téléphone : il ramène à la page d'où l'on vient (filtre et tri compris), et l'onglet de départ reste marqué. Ouverte directement, une fiche dépend de Médias.
- **Listes longues** : 50 éléments d'abord, les suivants arrivent seuls avant le bas de page. Rien à toucher : un anneau si l'attente se voit, « Réessayer » si le chargement échoue. Le tri et le filtre portent toujours sur toute la liste.
- **Accueil** : image de tête (prochaine sortie, sinon un média de la bibliothèque qui change chaque jour), lien « manquants » s'il y en a, rangées Prochaines sorties, films et séries (ordre différent chaque jour), puis Stockage. Ni téléchargements en cours ni « derniers arrivés ».
- **Agenda** : pas de carte englobante. La date sert de séparateur (« Jeudi 07/01/2027 » à gauche, « Dans 12 jours » à droite), suivie des sorties du jour ; titre puis épisode à sa droite ; une pastille seulement pour « Présent » ou « Manquant ».
- **Activité** : un seul graphique de charge avec sa légende, échelle en pourcentage à gauche et débit à droite ; au survol ou au toucher, un trait, un point sur chaque courbe et une infobulle alignée (couleur, nom, valeur). La file se cherche, se filtre et se trie sur une seule ligne. Pas d'onglet Journal. Les échecs identiques de l'historique sont regroupés (« 5 fois ») ; « Supprimer les échecs » les efface.
- **Recherche interactive** : au-dessus des résultats, le tri et « Masquer les qualités hors profil » sur une ligne et à la même hauteur ; la liste « Afficher » en plus sur grand écran.
- **Agenda** : intertitres de période (Aujourd'hui, Cette semaine, Ce mois-ci, puis le mois), date en grand à gauche, grande vignette et titre. Chaque image diffuse un halo très léger qui la dépasse et se fond en haut, en bas et sur les côtés (`--force-ambiance-legere`, `--fondu-halo`).

## 8. Chargement, performance et images

- **Navigation sans rechargement** (`app.js`, « navigation sans recharger la page ») : un lien interne ne remplace que le contenu ; la barre d'onglets et la recherche restent en place. L'onglet touché est marqué et son titre affiché aussitôt. Une page déjà vue revient telle quelle, à la même position, puis se met à jour en silence (seul ce qui a changé est touché). Une page nouvelle montre un squelette. Session expirée, nouvelle version ou réponse inattendue : navigation classique. Toute initialisation propre à une page passe par `equipePage()`, qui doit pouvoir être rappelée sans effet double.
- **Squelettes** aussi dans une page : saison, fenêtre, recherche, changement d'onglet d'Activité, valeur en cours de calcul (`.squelette-mot`). Un tri ou un filtre garde l'ancien contenu estompé.
- **Squelettes** à la forme exacte de la page attendue (`squelettePage`), avec les classes des vraies pages : rien ne bouge à l'arrivée du contenu. Ils pulsent en opacité, sans reflet qui glisse. Une nouvelle page principale demande son squelette.
- **Mouvements** : une sous-page entre par la droite et le retour ramène la page par la gauche, accueil et bouton retour du navigateur compris ; un onglet glisse du côté où il se trouve dans la barre (36 px, 420 ms, courbe de ressort) après que l'ancienne page s'est effacée sur place (120 ms), et le trait rouge de la barre le rejoint en 450 ms. Rien ne change dans la page pendant le mouvement : contenu reçu et mise à jour attendent la fin. Rien au premier affichage ni en mouvement réduit. À l'ouverture, l'accueil et la fiche d'un titre à ajouter restent sans animation. Affiches et vignettes de l'Agenda apparaissent en fondu une fois chargées. S'animent aussi : l'ouverture d'un menu et d'une saison, le contenu d'un onglet ou d'un tri, une affiche cochée, la capsule de sélection, une ligne retirée. Opacité et transformation seulement.
- **Tirer pour actualiser** met la page à jour sur place. **Retoucher l'onglet courant** remonte en haut.
- **Barre de progression fine** pour les envois de formulaire et les changements de tri ou de page.
- **Mise à jour immédiate** de l'écran pour les actions réversibles, avec retour arrière si le serveur refuse ; jamais pour une suppression.
- **Fichiers statiques** à nom empreinté, gardés un an (`immutable`), compressés en gzip. Les pages sont `no-store`. Budgets : CSS ≤ 30 Ko et JavaScript ≤ 21 Ko compressés.
- **Appels sortants** : toujours avec un délai maximal ; les appels TMDB identiques et simultanés n'en font qu'un.
- **Traces** : en-tête `Server-Timing` ; OpenTelemetry désactivé tant qu'aucun collecteur n'est configuré.
- **Images** : affiches (92, 185, 342 px) et images de fond (780, 1280 px) récupérées par le serveur, redimensionnées et mises en cache ; `width`, `height`, `alt` et `loading` obligatoires. Formats SVG et WebP ; seule exception, les icônes d'application `img/app-*.png` exigées par iOS et Android.
- **Application installable** : sur iOS, Partager › Sur l'écran d'accueil. Pas de service worker : une page restée ouverte compare son `data-build` à `/healthz` et se recharge si le serveur a changé.

## 9. Contenu et langue

Tout en français, tutoiement, dates `JJ/MM/AAAA`, heure sur 24 h. Tout texte affiché commence par une majuscule (fonction `maj` pour les valeurs venues du code). Ni point d'exclamation, ni jargon, ni nom de réglage technique dans un message. Les erreurs sont dites en français avec ce qu'il faut faire.

**Notifications Discord** : un seul modèle pour toutes. Le titre commence par **un seul** emoji de couleur, sans symbole à côté : 🟢 ajout, ⬆️ mise à niveau, 🔴 torrent retiré, sinon ✅ réussite, ⚠️ attention, ❌ échec, ⬇️ téléchargement lancé, ℹ️ information. Puis les informations clés séparées par un tiret simple « - » (dans le titre aussi), sans indexeur sur un ajout, les langues en drapeaux, et la raison en une phrase s'il y a un problème. La ligne « type » disparaît quand le symbole le dit déjà. Jamais de caractère `` ` `` (il s'affiche tel quel dans l'aperçu du téléphone), pas de nom de release, de chemin ni d'identifiant technique.

## 10. Vérification automatique

`go test ./internal/web` (`charte_test.go`) échoue en cas de : style en ligne ; couleur ou longueur en dur hors `tokens.css` ; marge non justifiée, `!important` ou « `> * + *` » ; bouton icône sans `title` et `aria-label` ; `<label for>` ; contraste sous le seuil ; plus de deux familles de polices embarquées ; image ni SVG ni WebP ou sans dimensions ; budget dépassé ; champ sans `autocomplete` ou bouton destructif non signalé ; `outline: none` ; texte sous 12 px ou champ sous 16 px ; « · » ou flèche décorative dans un gabarit ; tuile, marque, tableaux jumeaux, tri ou bloc dépliable hors règle.

Ce que les tests ne voient pas se contrôle à l'œil avant de livrer : captures à 320, 390 et 1280 px, en clair et en sombre, sans débordement horizontal.

## Décisions du 27/12/2026

- **Interrupteur** (Material 3) : rail arrondi contouré et petite pastille à l'arrêt ; en marche, rail rouge de la marque, pastille agrandie et cochée.
- **Carrousel d'accueil** : toute l'affiche est le lien, sans bouton ni infobulle ; une image à la fois, en fondu enchaîné (jamais de défilement), léger zoom, suivante après 7 s et en boucle, au balayage aussi ; points resserrés sur l'image. Mouvement réduit : ni zoom ni passage automatique.
- **Listes de tri** : le critère actif porte un chevron qui donne le sens.
- **Langues** (fiche) : drapeaux nommés par infobulle ; une langue sans drapeau reste écrite.
- **Fenêtre au contenu long** (Fichiers, Import manuel, recherche) : sa hauteur est fixée dès l'ouverture (`data-haute`).
- **Ambiance** : l'image du carrousel et de la fiche éclaire la page, très floutée et discrète (plus marquée en sombre). Absente en mode économie de données.
- **Fiche sur grand écran** : affiche en portrait à gauche, le reste à droite.
- **Colonnes d'Activité** : redimensionnables à la souris ; largeurs oubliées au rechargement.
- **Tableaux d'Activité** : une donnée par colonne (Source et Qualité séparées) ; aucune colonne plus étroite que son titre ; « Résoudre » est une icône à infobulle.
- **Mise à jour** : une ligne des Réglages (Système). « À jour », ou un bouton « Installer vX.Y.Z » confirmé ; pendant l'installation la page attend et se recharge.
- **Pas de fil d'Ariane** : le retour sur téléphone suffit.
- **Images en tête** : collées à la barre du haut, fondues dans la page en haut et en bas.
- **Fiche** : l'en-tête dit l'année et le statut, ni le type ni la taille.
- **Épisodes sur téléphone** : titre puis date et qualité à gauche, trois actions rondes à droite, comme l'en-tête d'une saison.
- **File d'attente sur grand écran** : État et Progression en colonnes distinctes, la barre remplit la sienne ; cellules centrées sur une même ligne.
- **Rangée d'outils** : champ, listes et boutons de même hauteur.
- **Infobulles** : jamais pour redire un texte visible ; sur un texte rogné, seulement quand il l'est (`data-bulle-rogne`).
- **Carrousel sur grand écran** : d'un bord à l'autre de la fenêtre, trois quarts de sa hauteur au plus.
- **Fiche sur grand écran** : l'affiche reste alignée en haut quand un volet se déplie.
- **Carrousel** : le survol de la souris n'arrête pas le défilement (il occupe toute la largeur).
- **File d'attente** : triée par avancement, le plus avancé d'abord ; sur grand écran le nom de la release n'est pas rogné.
- **Nom de release** : sur grand écran, lien vers la page du torrent (nouvel onglet) quand l'indexeur la donne ; souligné au survol.
- **Sélection dans la file (grand écran)** : une case par ligne et une en tête ; dès qu'une est cochée, une barre compte et supprime après confirmation ; l'actualisation attend.
- **Actions sans rechargement** : retirer, mettre en pause, relancer… n'actualisent que le bloc concerné ; le message s'affiche en bulle.
- **Messages sur grand écran** : en haut à droite, sous la barre, jamais sur les actions des tableaux.
- **Épisode** : un clic sur son titre déplie qualité, score, voix, sous-titres, taille, date et fichier.
- **Pastille d'affiche et de saison** : toujours présente ; vert = rien ne manque parmi ce qui est suivi et déjà diffusé (« 12 / 24 » est vert si les 12 autres ne sont pas sortis), orange = partiel, rouge = rien, bleu = en file.
- **Description d’une fiche** : au-delà de 250 caractères, extrait coupé entre deux mots, puis « Afficher la suite » / « Masquer ».
- **Téléchargements parallèles** : une release meilleure que celle en cours se télécharge à côté ; seul le meilleur fichier est gardé, l’autre sort d’Activité sans être supprimé de qBittorrent.
- **Bouton en cours d’envoi** : seul le texte est masqué, la roue reste visible.
- **Barres du stockage** : noires (clair) ou blanches (sombre) tant que 40 % du disque sont libres ; elles tirent vers le jaune sous 40 %, jaunes sous 30 %, orange sous 20 %, rouges sous 10 %.
- **Assistant de stockage** : sur l'accueil et dans les réglages, une barre unique pour tout le disque, découpée par dossier racine, du plus gros au plus petit : des teintes de l'encre (cinq, de la plus forte à la plus pâle), puis les autres fichiers, puis, à peine marquée, la place que prendront les téléchargements en cours ; le fond nu est l'espace libre. Quand la place manque, les teintes prennent la couleur d'alerte. Dessous, une ligne de 44 px par dossier, dans le même ordre, avec sa teinte et sa taille : c'est elle qui se touche, pas la barre. Une ligne ouvre les médias du dossier, du plus gros au plus petit, tailles toujours en Go et en pastille ; les saisons d'une série sont sur une colonne, reliées à elle par un fil. La corbeille supprime le média et ses fichiers, après confirmation.
- **Avertissement stockage** : part à garder libre réglable (deux chiffres) (10 % par défaut) ; en dessous, plus de recherche ni de téléchargement automatique.
- **Profil de qualité** : « comparer d’abord » (définition, qualité exacte ou score) se règle dans l’étape « Mises à niveau ».
- **Accueil** : le carrousel alterne les dernières sorties possédées et des films récents à ajouter (pastille « + » devant l’année) ; les rangées par thème mêlent aux titres possédés des films et séries absents, pastille « + » en bas à gauche ; un titre absent, depuis l’accueil ou la recherche, ouvre une fiche du même dessin qu’une fiche possédée (affiche, résumé, « Ajouter à la bibliothèque »), sans aucune animation à l’ouverture (image, halo et page) ; sous « films » et « séries », trois rangées par thème qui changent chaque jour.
- **Manquants** : une seconde pastille (bleue) compte ceux en cours de téléchargement, repris dans la phrase d’en-tête. Filtrer (en file, manquant), trier (titre, état ; par défaut état décroissant, les manquants avant ceux en file) et le bouton rond de recherche tiennent sur une ligne.
- **File d’attente sur téléphone** : lignes fixes (média, état, avancement, indexeur · qualité · taille · ancienneté, actions de même largeur) ; l’indexeur est toujours visible.
- **Indexeurs** : entre deux releases, la qualité du profil décide, puis le score ; à score égal, la priorité de l’indexeur (1 passe en premier).
- **Discord, langues** : l’audio sur une ligne, les sous-titres sur la suivante.
- **Recherche des manquants** : tout est cherché d’une traite, jusqu’à la réserve de disque ; notification « Espace disque manquant » (une par jour au plus).
- **Réglages, mise à jour** : l’état (« À jour ») est aligné à droite, suivi du bouton « Vérifier » (bouton secondaire compact).
- **Import, même nom** : un fichier en place de même nom n’est plus une quarantaine ; le meilleur reste, le reste du pack est importé.
- **Packs et intégrales** : pris dès qu’un épisode manque ; à l’import, seuls les épisodes manquants ou mieux notés entrent, les autres fichiers ne bougent pas.
- **Meilleures versions** : deux tâches réglables, matin et soir pour ce qui a moins d’un mois, la nuit du dimanche au lundi pour le reste ; jamais pour un fichier au plafond de son profil.
- **Score ou qualité** (réglable par profil) : un grand écart de score l’emporte sur la qualité, un petit écart laisse décider la qualité ; part minimale d’un pack à améliorer réglable.
- **Fin de partage** : après l’import, la durée de l’indexeur est confiée à qBittorrent, qui retire seul le torrent et ses fichiers, même mediahub éteint. Un torrent écarté à l’import suit la même règle.
- **Une seule méthode de comparaison** : la définition puis le score (la source ne départage que les égalités) ; plus de choix dans les profils. Carrousel : « S01E02 le JJ/MM/AAAA », zoom dès la première affiche.
- **Retirer un téléchargement** : par défaut, il sort seulement de mediahub et le torrent continue dans qBittorrent ; une case, décochée à chaque ouverture, supprime aussi le torrent et ses fichiers. La bibliothèque reste. Une release retirée en gardant son torrent n'est pas reprise par la recherche automatique.
- **Pistes audio vérifiées après chaque import** : sans français, les formats VF et MULTi sautent et le score est recalculé ; les sous-titres ne comptent pas. Sous le plancher de définition, une meilleure définition est prise sauf perte de plus de la moitié des points.
- **Imports** : le suivi et les imports ont leur propre boucle ; une recherche de plusieurs heures ne les retarde jamais.
- **Titre d’onglet** : « mediahub - Page ».
- **Activité** : un téléchargement en cours d’import affiche « import en cours » ; les pastilles des onglets et des filtres se mettent à jour toutes les 5 secondes.
- **Tâches planifiées** : une fréquence, des jours cochés, puis des heures précises ou une plage horaire ; la liste dit la planification en clair et le prochain passage. Triées par nom ; une tâche en cours montre « En cours » et une barre (avec faites/total quand il est connu), actualisée toutes les 3 secondes ; lancée à la main et pas encore commencée, elle montre « En attente ». Sans total connu, la barre entière respire. La fenêtre « Modifier » : interrupteur, fréquence, sept jours en boutons sur une ligne, puis une heure par ligne (croix pour la retirer, « Ajouter une heure »).
- **File d’activité** : « import en cours » est une pastille orange pleine, avec la barre de l’import ; ordre par défaut : import en cours, terminé, en cours, puis le reste.
- **Résoudre** : série en quarantaine, un tableau fichier par fichier (épisode reconnu, fichier en place, champ « Langues des releases MULTi » dans la fiche, numéro modifiable) ; film, choix de la vidéo à importer.
- **Anime** : un fichier « S01E1156 » dont la saison 1 n’a pas cet épisode est lu comme le numéro absolu 1156.
- **File d’activité** : une quarantaine est à 100 % et remonte sous l’import en cours.
- **Recherche interactive** : au survol du score ou des motifs (au toucher sur téléphone), la même infobulle, une étiquette par format personnalisé (« Nom +900 ») ou par motif de rejet.
- **Français exigé** : si le profil pénalise l’absence de français, un fichier sans piste française part en quarantaine avant que l’ancien soit touché (« Résoudre » permet de forcer).
- **MULTi d’un anime** : français et japonais ; français et anglais seuls ne valent pas MULTi.
- **Résoudre** : boutons « Tout cocher » et « Recommandé » (sans fichier, meilleur score, ou même score et meilleure qualité ; coché d'avance), listes des épisodes réels. Pastilles : « Épisode déjà importé » suivie de « score en place → nouveau score » (verte si le score monte, rouge s'il baisse, neutre à égalité), ou « Pas d'épisode existant ».
- **Flèche « → »** : permise entre une valeur et celle qui la remplace, pas comme décoration.
- **Import d'épisodes** : un fichier en place mieux noté n'est jamais remplacé, sauf si le profil tolère une baisse (recherche automatique seulement). Une release choisie à la main dont aucun épisode ne convient attend dans « Résoudre ».
- **Comptes** : « Administrateur » (tous les droits) ou « Membre » (ajout et recherche automatique, le reste en lecture seule). Réglages › Comptes.
- **MULTi à prouver** : sans mention du français, groupe français connu ou indexeur français, « MULTi » ne compte pas.
- **Comptes** : tableau et fenêtres « Ajouter »/« Modifier », comme les indexeurs.
- **Scores à jour** : modifier un profil ou un format recalcule les fichiers en place.
- **Langues des « MULTi »** : champ « Langues des releases MULTi » dans la fiche de chaque indexeur ; aucune règle propre à un tracker.
- **Points d’un profil** : les fichiers gardent leurs étiquettes, leur score est recalculé à l’enregistrement.
- **Champ à plusieurs choix** : pastilles dans le champ, liste défilante avec drapeaux, dans le flux de la fenêtre.
- **Recherche interactive** : « Masquer les qualités hors profil » est actif par défaut ; un appui affiche tout, un second masque à nouveau.
- **Fenêtres** : un champ par ligne, aussi sur ordinateur. Réglages courts : libellé et explication à gauche, contrôle à droite (`.option-ligne`, à ne pas confondre avec `.reglage` de la page Réglages).
- **Fenêtres** : fermer abandonne la saisie ; la réouverture montre les valeurs enregistrées, à la première étape. Toucher la zone assombrie ferme toujours la fenêtre.
- **Manquants** : colonnes Diffusion, Statut, Dernier résultat (une phrase : nombre de releases, motif de refus ou erreur).
- **Résoudre** : association des fichiers aux épisodes dans l'ordre (dans les deux sens), à partir d'un épisode choisi.
- **Scripts** : les lignes de commentaire et l'indentation ne sont pas envoyées au navigateur.
- **Accueil** : carrousel, prochaines sorties, catégories, stockage. Ni rangées « films » et « séries », ni pastille des manquants.
- **Activité** : pas de pagination ; l'historique se charge 50 lignes à la fois au défilement, comme Médias. Sur téléphone, à droite de l'affiche carrée : titre et saisons, release, pastille d'état, chacun rogné à une ligne ; le haut des lettres du titre est au ras du haut de l'affiche, le bas de la pastille au ras de son bas. Sur ordinateur l'état garde sa colonne et c'est le bas de la release qui touche le bas de l'affiche. Une release à résoudre montre « Résoudre » à la place de la pause.
- **Confirmation** : deux boutons pleins de même taille, aucun présélectionné à l'ouverture.
- **Fenêtres** : à l'ouverture, aucun bouton ni champ n'est présélectionné ; la touche Tab mène au premier. À la fermeture, rien n'est encadré.
- **Lancement** : logo centré sur le fond du thème, sans texte (images d'iOS et page `/` à l'ouverture sur téléphone), au même endroit du début à la fin : la page le remonte d'une demi-barre d'état (`--recentrage`). Une fois l'accueil chargé dessous et la page au calme (1,2 s d'attente au plus), le voile se dissout en 480 ms et le logo s'efface en grandissant à peine (opacité et transformation seules) ; seule animation d'ouverture de l'accueil.
- **Indexeurs** : « Score bonus » (0 par défaut) compte comme un format personnalisé : minimum du profil, comparaison avec le fichier en place, import et score affiché, partout le même chiffre.
- **Ajout d'un média** : profil et dossier racine sont vides (« Choisir… ») et obligatoires ; chaque type dit ce qu'il est.
- **Profils de qualité** et **Formats personnalisés** : même présentation, une seule liste valable pour les films et les séries. « Ajouter » en haut ; nom rogné à une ligne, pastille dessous sur téléphone, boutons Modifier, Dupliquer et Supprimer à droite.
- **Recherche d'une série** : sur la fiche, « Rechercher » lance la recherche automatique ; la recherche interactive se fait par saison ou par épisode. Un film garde le choix Automatique ou Interactive.
- **Réglages** : « Thème » et « Déconnexion » sont deux boutons tout en haut. Pas de page Santé : la notification de test est dans Notifications.
- **Messages** : une bulle seulement pour une erreur ou un résultat invisible à l'écran (recherche lancée, test, nommage). Jamais « Fait », « Enregistré » ou « Supprimé » quand la page le montre déjà.
- **Langues** : un drapeau pour chaque langue connue (`internal/langue`, `img/drapeaux.svg`), son nom au survol ; une langue inconnue n'est pas citée.
- **Taille des releases** : aucun réglage par qualité. Une seule limite dans le moteur, 2 Go par minute, sans minimum.
- **Recherche dans la bibliothèque et la file** : les accents, les majuscules et la forme des apostrophes, tirets et points ne comptent pas.

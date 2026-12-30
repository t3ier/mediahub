// Améliorations progressives : tout fonctionne sans ce script (formulaires et liens classiques).
(function () {
  "use strict";
  var $ = function (s, r) { return (r || document).querySelector(s); };
  var $$ = function (s, r) { return Array.prototype.slice.call((r || document).querySelectorAll(s)); };

  var principal = $("#contenu"), htmlServi = principal && principal.innerHTML; // tel que servi, avant toute retouche du script

  // --- iPhone, iPad : pas de zoom automatique au focus d'un champ (le zoom à deux doigts reste possible) ----------------
  if (/iPhone|iPad|iPod/.test(navigator.userAgent) || (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1)) {
    var vue = $('meta[name="viewport"]');
    if (vue && !/maximum-scale/.test(vue.content)) vue.content += ", maximum-scale=1";
  }

  // --- couleur de la barre du navigateur : lue dans les jetons (jamais dupliquée) ---------------------------------------
  function couleurBarre() {
    var m = $("meta[name=theme-color]") || document.head.appendChild(Object.assign(document.createElement("meta"), { name: "theme-color" }));
    m.content = getComputedStyle(document.body).backgroundColor; // --fond résolu dans le thème courant
  }
  couleurBarre();
  if (window.matchMedia) matchMedia("(prefers-color-scheme: dark)").addEventListener("change", function () { setTimeout(couleurBarre, 0); });

  // --- mise à jour automatique : une page restée ouverte (application installée sur l'écran d'accueil, onglet ancien)
  // se recharge quand le serveur a été mis à jour. Vérifié au retour au premier plan, au plus une fois par minute ;
  // jamais pendant une saisie ou avec une fenêtre ouverte.
  var construit = document.documentElement.getAttribute("data-build"), vuA = 0;
  function verifieVersion() {
    if (!construit || document.hidden || Date.now() - vuA < 60000) return;
    vuA = Date.now();
    fetch("/healthz", { cache: "no-store" }).then(function (r) { return r.json(); }).then(function (j) {
      var a = document.activeElement;
      if (!j.build || j.build === construit || $("dialog[open]") || (a && /^(INPUT|TEXTAREA|SELECT)$/.test(a.tagName))) return;
      location.reload();
    }).catch(function () {});
  }
  document.addEventListener("visibilitychange", verifieVersion);
  window.addEventListener("pageshow", function (e) { if (e.persisted) verifieVersion(); });

  // --- barre de chargement ---------------------------------------------------------------
  var barre = $("#barre-chargement");
  function demarre() { if (!barre) return; barre.className = ""; void barre.offsetWidth; barre.className = "actif"; }
  function termine() { if (barre) barre.className = "fini"; }
  window.addEventListener("pageshow", function (e) {
    termine();
    if (e.persisted) $$("button.est-charge").forEach(function (b) { b.classList.remove("est-charge"); b.disabled = false; });
  });
  // --- notifications éphémères -------------------------------------------------------------
  var zone = $("#toasts");
  function toast(texte, erreur) {
    if (!zone) return;
    var t = document.createElement("div");
    t.className = "toast" + (erreur ? " err" : "");
    t.setAttribute("role", erreur ? "alert" : "status");
    t.textContent = texte;
    zone.appendChild(t);
    setTimeout(function () { t.classList.add("sortie"); setTimeout(function () { t.remove(); }, 250); }, erreur ? 8000 : 4500);
  }
  function annonce(f) { var t = f.textContent.trim(); toast(t, /échec|erreur|impossible|indisponible|introuvable|inconnu|illisible|refusé|expiré|annulée|pas répondu|inchangé|^(non|aucun|attention) /i.test(t)); f.remove(); }
  function calme() { return matchMedia("(prefers-reduced-motion: reduce)").matches; }

  // --- envoi de formulaire : pas de double envoi, indicateur de chargement ------------------------------
  document.addEventListener("submit", function (e) {
    var f = e.target;
    if (e.defaultPrevented || f.dataset.suivi !== undefined) return;
    if ((f.getAttribute("method") || "get").toLowerCase() === "get") return; // filtre ou recherche : affiché sans recharger, doit pouvoir repartir aussitôt
    if (f.dataset.envoye) { e.preventDefault(); return; }
    f.dataset.envoye = "1";
    var b = e.submitter || $("button[type=submit], button:not([type])", f);
    if (b) b.classList.add("est-charge");
    demarre();
    setTimeout(function () { delete f.dataset.envoye; }, 15000);
  });
  window.addEventListener("pageshow", function () { $$("form").forEach(function (f) { delete f.dataset.envoye; }); });

  document.addEventListener("change", function (e) { var t = e.target; if (t.matches && t.matches("[data-auto-envoi]") && t.form) t.form.requestSubmit(); });
  // saisie dans un filtre : envoi automatique 400 ms après la dernière frappe
  var minuteurSaisie;
  document.addEventListener("input", function (e) {
    var t = e.target;
    if (!(t.matches && t.matches("[data-auto-saisie]") && t.form)) return;
    clearTimeout(minuteurSaisie);
    minuteurSaisie = setTimeout(function () { t.form.requestSubmit(); }, 400);
  });

  // Rien n'est présélectionné à l'ouverture d'une fenêtre. Toucher hors de son cadre la ferme, si l'appui a aussi commencé
  // dehors. L'écoute est posée sur la fenêtre elle-même : un iPhone n'envoie pas ce toucher au document.
  function ouvreFen(d) {
    if (d.open) return;
    var dehors = function (e) { var r = d.getBoundingClientRect(); return e.target === d && (e.clientY < r.top || e.clientY > r.bottom || e.clientX < r.left || e.clientX > r.right); }, appui;
    d.onpointerdown = function (e) { appui = dehors(e); };
    d.onclick = function (e) { if (appui && dehors(e)) d.close(); };
    d.tabIndex = -1; d.showModal(); d.focus();
  }

  // --- confirmation par dialogue (data-confirme="message") ------------------------------------------
  var dlg;
  document.addEventListener("submit", function (e) {
    var f = e.target, src = e.submitter, msg = (src && src.dataset.confirme) || f.dataset.confirme; // le bouton peut porter sa propre confirmation (formulaire partagé)
    if (!msg || f.dataset.ok) return;
    e.preventDefault(); delete f.dataset.envoye;
    if (!dlg) {
      dlg = document.createElement("dialog");
      dlg.innerHTML = '<p data-m></p><label><input type="checkbox"> <span data-o></span></label><div class="actions"><button type="button" class="btn-secondaire" data-non>Annuler</button><button type="button" class="btn-danger" data-oui>Confirmer</button></div>';
      document.body.appendChild(dlg);
    }
    $("[data-m]", dlg).textContent = msg;
    var coche = $("input", dlg), option = f.dataset.option; // choix facultatif (data-option), envoyé dans le champ « fichiers »
    coche.checked = false; coche.parentNode.hidden = !option; $("[data-o]", dlg).textContent = option || "";
    var verbe = src && (src.textContent.trim() || src.getAttribute("aria-label") || "").split(" ")[0];
    $("[data-oui]", dlg).textContent = verbe && verbe !== "OK" ? verbe : "Confirmer";
    ouvreFen(dlg);
    $("[data-non]", dlg).onclick = function () { dlg.close(); };
    $("[data-oui]", dlg).onclick = function () { dlg.close(); if (option) f.elements.fichiers.value = coche.checked ? "1" : ""; f.dataset.ok = "1"; if (src) f.requestSubmit(src); else f.requestSubmit(); delete f.dataset.ok; };
  }, true);

  // --- suivi des épisodes : <form data-suivi> ---------------------------------------------------------------
  // Envoie en arrière-plan et met à jour les yeux et la pastille de la saison, sans recharger la page.
  function oeil(b, suivi) {
    b.value = suivi ? "0" : "1";
    b.classList.toggle("actif", suivi);
    b.setAttribute("aria-pressed", suivi ? "true" : "false");
    b.title = suivi ? "Surveillé : ne plus surveiller" : "Non surveillé : surveiller";
    b.setAttribute("aria-label", suivi ? "Ne plus surveiller" : "Surveiller");
    var u = $("use", b);
    if (u) u.setAttribute("href", u.getAttribute("href").replace(/#.*$/, "#" + (suivi ? "oeil" : "oeil-barre")));
  }
  // Compteur de la saison : les épisodes ne sont chargés qu'à l'ouverture, avant cela le total vient de la page (data-total, data-mon).
  function compteSuivi(saison, mon) {
    var p = $("[data-suivi-compte]", saison);
    if (!p) return;
    var yeux = $$("[data-oeil]", saison), total = +p.dataset.total, manque = mon ? mon === total ? +p.dataset.sans : +p.dataset.manque : 0;
    if (saison.dataset.charge !== undefined) { total = yeux.length; mon = $$("[data-oeil].actif", saison).length; manque = $$("[data-sans] [data-oeil].actif", saison).length; }
    p.dataset.mon = mon;
    var bas = $("[data-saison-bascule]", saison), tous = total > 0 && mon === total;
    if (bas) {
      bas.value = tous ? "0" : "1"; bas.classList.toggle("actif", tous);
      bas.title = tous ? "Tous les épisodes sont surveillés : ne plus rien surveiller" : "Surveiller tous les épisodes de la saison";
      bas.setAttribute("aria-label", tous ? "Ne plus rien surveiller" : "Tout surveiller");
      var ic = $("use", bas); if (ic) ic.setAttribute("href", ic.getAttribute("href").replace(/#.*$/, "#" + (tous ? "oeil" : "oeil-barre")));
    }
    p.className = "badge " + (+p.dataset.have ? manque ? "warn" : "ok" : manque ? "err" : ""); // rien ne manque si tout ce qui est suivi et diffusé est là
  }
  document.addEventListener("submit", function (e) {
    var f = e.target;
    if (f.dataset.suivi === undefined) return;
    e.preventDefault();
    var b = e.submitter;
    if (!b) return;
    var saison = f.closest("details"), suivi = b.value === "1", p = $("[data-suivi-compte]", saison);
    var yeux = f.querySelector("[name=episode]") ? [b] : $$("[data-oeil]", saison);
    var avant = yeux.map(function (y) { return y.classList.contains("actif"); }), monAvant = p ? +p.dataset.mon : 0;
    var corps = new URLSearchParams(new FormData(f)); corps.set("suivi", b.value);
    function applique(etats, mon) { yeux.forEach(function (y, i) { oeil(y, etats[i]); }); compteSuivi(saison, mon); }
    applique(yeux.map(function () { return suivi; }), suivi && p ? +p.dataset.total : 0);
    fetch(f.action, { method: "POST", body: corps, headers: { "X-Requested-With": "fetch" }, credentials: "same-origin" })
      .then(function (r) { if (!r.ok) throw new Error(r.status); })
      .catch(function () { applique(avant, monAvant); toast("Échec de l'enregistrement. Rien n'a été modifié.", true); });
  });

  // --- saisons : les épisodes sont chargés à la première ouverture (fragment), pas avec la page --------------------------
  function chargeSaison(saison) {
    var zone = $("[data-saison-url]", saison);
    if (!zone || saison.dataset.charge !== undefined || saison.dataset.encours !== undefined) return;
    saison.dataset.encours = "1";
    // le squelette n'apparaît que si le chargement dure : une réponse rapide remplace directement le lien, sans clignotement
    zone.innerHTML = "";
    var attente = setTimeout(function () { zone.innerHTML = squelettes(6, true); }, 150);
    var url = zone.getAttribute("data-saison-url") + "?fragment=1";
    fetch(url, { credentials: "same-origin" })
      .then(function (r) { if (r.redirected && r.url.indexOf("/login") >= 0) location.reload(); if (!r.ok) throw new Error(r.status); return r.text(); })
      .then(function (h) {
        clearTimeout(attente); zone.innerHTML = zone.servi = h; saison.dataset.charge = "1"; delete saison.dataset.encours;
        compteSuivi(saison);
      })
      .catch(function () {
        clearTimeout(attente); delete saison.dataset.encours;
        zone.innerHTML = '<p class="err">Chargement impossible. <a href="' + zone.getAttribute("data-saison-url") + '" data-reessaie>Réessayer</a></p>';
      });
  }
  // Page remise à jour sur place : une saison fermée se relira à l'ouverture, une saison ouverte est relue en silence.
  function relitSaisons() {
    $$("details.card[data-charge]").forEach(function (saison) {
      var zone = $("[data-saison-url]", saison);
      if (!saison.open || !zone) { delete saison.dataset.charge; return; }
      fetch(zone.getAttribute("data-saison-url") + "?fragment=1", { credentials: "same-origin" })
        .then(function (r) { return r.ok && !r.redirected ? r.text() : zone.servi; })
        .then(function (h) { if (h !== zone.servi && !enUsage()) { zone.innerHTML = zone.servi = h; compteSuivi(saison); } })
        .catch(function () {});
    });
  }
  document.addEventListener("toggle", function (e) { if (e.target.matches && e.target.matches("details.card") && e.target.open) chargeSaison(e.target); }, true);
  document.addEventListener("click", function (e) {
    var a = e.target.closest && e.target.closest("a[data-reessaie]");
    if (!a) return;
    e.preventDefault(); chargeSaison(a.closest("details"));
  });
  // --- squelettes : n lignes (ou n rangées de cellules, pour un tableau) qui apparaissent une à une pendant un chargement ---
  function squelettes(n, tableau) {
    var h = '<div class="squelette-pile" role="status" aria-label="Chargement en cours">', i, j;
    for (i = 0; i < n; i++) {
      if (!tableau) { h += '<div class="squelette squelette-ligne"></div>'; continue; }
      h += '<div class="squelette-rangee">';
      for (j = 0; j < 6; j++) h += '<div class="squelette"></div>';
      h += '</div>';
    }
    return h + '</div>';
  }

  // --- recherche : temporisation 250 ms, 2 caractères minimum, requête précédente annulée -----------------------
  var ctrl, timer;
  function suggere(input, boite) {
    clearTimeout(timer);
    var q = input.value.trim();
    if (q.length < 2) { boite.hidden = true; return; }
    timer = setTimeout(function () {
      if (ctrl) ctrl.abort();
      ctrl = new AbortController();
      boite.hidden = false;
      boite.innerHTML = squelettes(3);
      fetch("/recherche/suggestions?q=" + encodeURIComponent(q), { signal: ctrl.signal, credentials: "same-origin" })
        .then(function (r) { if (r.redirected && r.url.indexOf("/login") >= 0) location.reload(); if (!r.ok) throw new Error(r.status); return r.text(); })
        .then(function (h) { boite.innerHTML = h; })
        .catch(function (err) { if (err.name !== "AbortError") boite.innerHTML = '<p class="muted">Recherche indisponible.</p>'; });
    }, 250);
  }
  $$("[data-suggere]").forEach(function (input) {
    var boite = document.createElement("div");
    boite.className = "suggestions"; boite.hidden = true;
    input.parentNode.appendChild(boite);
    input.addEventListener("input", function () { suggere(input, boite); });
    input.addEventListener("keydown", function (e) { // flèches : parcourir ; Entrée : ouvrir ; Échap : fermer
      if (e.key === "Escape") { boite.hidden = true; return; }
      var liens = boite.hidden ? [] : $$("a", boite), i = -1;
      liens.forEach(function (a, n) { if (a.getAttribute("aria-selected") === "true") i = n; });
      if (e.key === "Enter" && i >= 0) { e.preventDefault(); liens[i].click(); return; }
      if (!liens.length || (e.key !== "ArrowDown" && e.key !== "ArrowUp")) return;
      e.preventDefault();
      i = e.key === "ArrowDown" ? (i + 1) % liens.length : (i <= 0 ? liens.length : i) - 1;
      liens.forEach(function (a, n) { a.setAttribute("aria-selected", n === i ? "true" : "false"); });
      liens[i].scrollIntoView({ block: "nearest" });
    });
    document.addEventListener("click", function (e) { if (!input.parentNode.contains(e.target)) boite.hidden = true; });
  });

  // --- tirer pour actualiser (écran tactile, en haut de page) -----------------------------------------------------------
  // Geste strictement vertical : un balayage horizontal (graphiques de l'activité, bandeaux défilants) qui dérive vers le bas
  // ne doit jamais recharger la page, et un geste commencé sur une zone qui défile en largeur est ignoré.
  var y0 = null, x0 = 0, pastille;
  function tire(dy) { // la pastille suit le doigt avec une résistance ; 0 : elle disparaît
    if (!pastille) {
      if (!dy) return;
      pastille = document.body.appendChild(document.createElement("div"));
      pastille.className = "tirer"; pastille.setAttribute("aria-hidden", "true"); pastille.textContent = "↓";
    }
    pastille.style.translate = "-50% " + Math.round(dy * 90 / (90 + dy) * 1.4) + "px"; // exception : la position suit le doigt
    pastille.classList.toggle("actif", dy > 0);
    pastille.classList.toggle("pret", dy > 110);
  }
  function vertical(t) { var dy = t.clientY - y0; return dy > 10 && Math.abs(t.clientX - x0) < dy / 3 && window.scrollY === 0 ? dy : 0; }
  document.addEventListener("touchstart", function (e) {
    var t = e.target, t0 = e.touches[0];
    var libre = window.scrollY === 0 && !document.querySelector("dialog[open]") && e.touches.length === 1 && !(t.closest && t.closest(".defile-x, [data-metriques]"));
    y0 = libre ? t0.clientY : null; x0 = t0.clientX;
  }, { passive: true });
  document.addEventListener("touchmove", function (e) { if (y0 !== null) tire(vertical(e.touches[0])); }, { passive: true });
  document.addEventListener("touchend", function (e) {
    if (y0 !== null) {
      if (vertical(e.changedTouches[0]) > 110 && !document.querySelector("dialog[open]")) { pastille.classList.add("tourne"); actualise().then(function () { pastille.classList.remove("tourne"); tire(0); }); }
      else tire(0);
    }
    y0 = null;
  }, { passive: true });
  document.addEventListener("touchcancel", function () { y0 = null; tire(0); }, { passive: true });

  // --- menu déroulant (tri) : se referme au clic ailleurs et à Échap -----------------------------------------------------
  document.addEventListener("click", function (e) { $$("details.menu-tri[open]").forEach(function (d) { if (e.target.closest(".fiche-actions .menu-tri-liste") || !d.contains(e.target) && !(d.matches(".langues-menu") && d.closest("[data-langues]").contains(e.target))) d.open = false; }); });
  document.addEventListener("keydown", function (e) {
    if (e.key !== "Escape") return;
    $$("details.menu-tri[open]").forEach(function (d) { e.preventDefault(); d.open = false; $("summary", d).focus(); }); // Échap ferme le menu, pas la fenêtre qui le contient
  });

  // --- fenêtres (dialog) : ouverture, fermeture, copie d'un lien ------------------------------------
  document.addEventListener("click", function (e) {
    var t = e.target;
    var o = t.closest && t.closest("[data-ouvre]");
    if (o) { var d = document.getElementById(o.getAttribute("data-ouvre")); if (d && d.showModal) { e.preventDefault(); ouvreFen(d); } return; }
    var f = t.closest && t.closest("[data-ferme]");
    if (f) { var p = f.closest("dialog"); if (p) { e.preventDefault(); p.close(); } return; }
    var c = t.closest && t.closest("[data-copie]");
    if (c) {
      var src = document.getElementById(c.getAttribute("data-copie"));
      if (src && navigator.clipboard) navigator.clipboard.writeText(src.textContent.trim()).then(function () { toast("Lien copié."); }, function () { toast("Copie impossible : sélectionne le lien à la main.", true); });
    }
  });

  // --- heures d'une tâche : une case de plus à la demande, une croix pour l'enlever ------------------------------------
  document.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-ajoute-heure], [data-retire-heure]"), h;
    if (!b) return;
    if (b.matches("[data-retire-heure]")) { h = b.parentNode; $("input", h).value = ""; h.setAttribute("data-libre", ""); }
    else if ((h = $("[data-libre]", b.parentNode))) { h.removeAttribute("data-libre"); $("input", h).focus(); }
  });

  // --- sélecteur de dossier du serveur (fenêtre « Parcourir » des dossiers racines) -------------------------------------
  var parcCible = null, parcCtrl;
  function parcourt(chemin) {
    var dlgP = $("#parcourir"), corps = $("[data-parcours-corps]", dlgP), ok = $("[data-choisir]", dlgP);
    if (parcCtrl) parcCtrl.abort();
    parcCtrl = new AbortController();
    ok.disabled = true;
    corps.innerHTML = squelettes(5, false);
    fetch("/dossiers/parcourir?chemin=" + encodeURIComponent(chemin), { signal: parcCtrl.signal, credentials: "same-origin" })
      .then(function (r) { if (r.redirected && r.url.indexOf("/login") >= 0) location.reload(); if (!r.ok) throw new Error(r.status); return r.text(); })
      .then(function (h) {
        corps.innerHTML = h;
        var c = $("[data-courant]", corps);
        ok.disabled = !c || !!$(".flash", corps);
        ok.setAttribute("data-choisir", c ? c.getAttribute("data-courant") : "");
        corps.scrollTop = 0;
      })
      .catch(function (err) { if (err.name !== "AbortError") corps.innerHTML = '<p class="muted">Liste des dossiers indisponible.</p>'; });
  }
  document.addEventListener("click", function (e) {
    var t = e.target, dlgP = $("#parcourir");
    if (!dlgP || !t.closest) return;
    var b = t.closest("[data-parcourir]");
    if (b) {
      parcCible = b.closest(".champ").querySelector("input[name=chemin]");
      ouvreFen(dlgP);
      parcourt(parcCible.value);
      return;
    }
    var v = t.closest("[data-va]");
    if (v && dlgP.contains(v)) { parcourt(v.getAttribute("data-va")); return; }
    var c = t.closest("[data-choisir]");
    if (c && dlgP.contains(c) && parcCible && c.getAttribute("data-choisir")) {
      parcCible.value = c.getAttribute("data-choisir");
      parcCible.dispatchEvent(new Event("input", { bubbles: true }));
      var al = $("[data-alerte-ecriture]", parcCible.closest(".champ")), cc = $("[data-courant]", dlgP);
      if (al) al.hidden = !cc || cc.getAttribute("data-ecrit") !== "0";
      dlgP.close();
      return;
    }
    var h = t.closest("[data-aide-ecriture]");
    if (h) {
      var dlgA = $("#aide-ecriture"), corpsA = $("[data-aide-corps]", dlgA);
      corpsA.innerHTML = squelettes(3, false);
      ouvreFen(dlgA);
      fetch("/dossiers/aide-ecriture?chemin=" + encodeURIComponent(h.closest(".champ").querySelector("input[name=chemin]").value), { credentials: "same-origin" })
        .then(function (r) { if (r.redirected && r.url.indexOf("/login") >= 0) location.reload(); if (!r.ok) throw new Error(r.status); return r.text(); })
        .then(function (x) { corpsA.innerHTML = x; })
        .catch(function () { corpsA.innerHTML = '<p class="muted">Aide indisponible.</p>'; });
    }
  });
  // une saisie à la main efface l'alerte : elle ne vaut que pour le dossier choisi dans le sélecteur
  document.addEventListener("input", function (e) {
    var i = e.target;
    if (i.matches && i.matches("input[name=chemin]") && e.isTrusted) { var al = i.closest(".champ") && $("[data-alerte-ecriture]", i.closest(".champ")); if (al) al.hidden = true; }
  });

  // --- carrousel d'accueil : une image à la fois, en fondu, toutes les 7 secondes et en boucle --------------------------
  // Pas de défilement : l'affiche ne peut pas rester entre deux images, et la dernière mène naturellement à la première.
  function carrousel() {
    var c = $("[data-carrousel]");
    if (!c) return;
    if (c.reprend) { c.reprend(); return; } // la page revient à l'écran
    var piste = $("[data-piste]", c), diapos = $$(".heros", c), points = $$("[data-diapo]", c), halos = $$(".ambiance > img", c), n = diapos.length;
    var fixe = matchMedia("(prefers-reduced-motion: reduce)").matches, minuteur, courante = 0, depart = null;
    function attend() { clearTimeout(minuteur); if (n > 1 && !fixe) minuteur = setTimeout(function () { if (!c.isConnected) return; if (document.hidden) attend(); else montre(courante + 1); }, 7000); }
    function montre(i) {
      courante = (i + n) % n; c.classList.add("anime");
      [diapos, halos].forEach(function (l) { l.forEach(function (x, k) { x.classList.toggle("actif", k === courante); }); });
      points.forEach(function (p, k) { p.setAttribute("aria-current", k === courante ? "true" : "false"); });
      attend();
    }
    points.forEach(function (p, k) { p.addEventListener("click", function () { montre(k); }); });
    piste.addEventListener("touchstart", function (e) { clearTimeout(minuteur); depart = e.touches[0]; }, { passive: true });
    piste.addEventListener("touchend", function (e) {
      if (!depart) return;
      var dx = e.changedTouches[0].clientX - depart.clientX, dy = e.changedTouches[0].clientY - depart.clientY;
      depart = null;
      if (n > 1 && Math.abs(dx) > 40 && Math.abs(dx) > Math.abs(dy)) montre(courante + (dx < 0 ? 1 : -1)); else attend();
    }, { passive: true });
    piste.addEventListener("touchcancel", function () { depart = null; attend(); }, { passive: true });
    c.addEventListener("focusin", function (e) { if (e.target.matches(":focus-visible")) clearTimeout(minuteur); }); // au clavier seulement
    c.addEventListener("focusout", attend);
    c.reprend = attend;
    attend(); // la première affiche est déjà en place : la retirer pour la remettre rejouait son fondu à l'ouverture
  }

  // --- mise à jour en cours : la page se recharge quand le service a changé de version (ou au bout de 3 minutes) ------
  function majEnCours() {
    var el = $("[data-maj-en-cours]");
    if (!el || el.suivie) return;
    el.suivie = true;
    var avant = null, fin = Date.now() + 180000;
    (function attend() {
      fetch("/healthz", { cache: "no-store" }).then(function (r) { return r.json(); }).then(function (j) {
        if (avant === null) avant = j.build;
        else if (j.build !== avant) fin = 0;
      }).catch(function () { }).then(function () {
        if (!el.isConnected) el.suivie = false;
        else if (Date.now() >= fin) location.replace("/reglages"); else setTimeout(attend, 3000);
      });
    })();
  }

  // --- graphiques de charge du serveur (Activité) : relevé toutes les 5 secondes, 5 minutes affichées ---------------------
  // Survol à la souris, toucher ou glisser au doigt : un curseur vertical et une infobulle donnent les valeurs exactes.
  var mAt = 0, mCtrl, mDonnees = null, mCurseur = null, M_FENETRE = 300000;
  function mTaux(o) {
    if (o < 1024) return Math.round(o) + " o/s";
    if (o < 1048576) return (o / 1024).toLocaleString("fr-FR", { maximumFractionDigits: 1 }) + " Ko/s";
    return (o / 1048576).toLocaleString("fr-FR", { maximumFractionDigits: 1 }) + " Mo/s";
  }
  function mGo(o) { return (o / 1073741824).toLocaleString("fr-FR", { maximumFractionDigits: 1 }) + " Go"; }
  function mTrace(pts, cle, fin, max) {
    var d = "", i, x, y;
    for (i = 0; i < pts.length; i++) {
      x = 120 * (1 - (fin - pts[i].t) / M_FENETRE);
      if (x < 0) continue;
      y = 40 - Math.min(1, pts[i][cle] / max) * 40;
      d += (d ? " L" : "M") + x.toFixed(1) + " " + y.toFixed(1);
    }
    return d;
  }
  // Une seule échelle en pourcentage : le réseau est rapporté à son plus haut débit des 5 minutes.
  var M_SERIES = ["cpu", "mem", "rx", "tx"];
  // Cache des 5 dernières minutes (localStorage) : l'ouverture de la page, ou de l'application sur téléphone, affiche tout de suite
  // la courbe au lieu de repartir de zéro ; le serveur reste la référence et complète ce qui manque (après un redémarrage, par exemple).
  var M_CLE = "mh.charge", M_DUREE = 300000;
  function mCacheLit() {
    try { var c = JSON.parse(localStorage.getItem(M_CLE) || "null"); return c && c.points ? c : null; } catch (err) { return null; }
  }
  function mFusion(j) {
    var srv = j.points || [], c = mCacheLit(), pts = srv;
    if (c && c.points.length) {
      var debut = srv.length ? srv[0].t : Infinity;
      pts = c.points.filter(function (p) { return p.t < debut; }).concat(srv);
    }
    if (pts.length) {
      var fin = pts[pts.length - 1].t;
      pts = pts.filter(function (p) { return p.t > fin - M_DUREE; });
    }
    var r = { every: j.every, memTotal: j.memTotal || (c && c.memTotal) || 0, points: pts };
    try { localStorage.setItem(M_CLE, JSON.stringify(r)); } catch (err) { /* stockage plein ou refusé : sans cache */ }
    return r;
  }
  function mVal(box, cle, texte) { $('[data-val="' + cle + '"]', box).textContent = texte; }
  function mMaj(box, j) {
    var pts = j.points || [], der = pts[pts.length - 1];
    mDonnees = null;
    if (!der) { M_SERIES.forEach(function (k) { mVal(box, k, "indisponible"); }); return; }
    var pic = 1024;
    pts.forEach(function (p) { pic = Math.max(pic, p.rx, p.tx); });
    mDonnees = { pts: pts, fin: der.t, memTotal: j.memTotal || 0, pic: pic };
    M_SERIES.forEach(function (k) { $('[data-ligne="' + k + '"]', box).setAttribute("d", mTrace(pts, k, der.t, k === "cpu" || k === "mem" ? 100 : pic)); });
    mVal(box, "cpu", Math.round(der.cpu) + " %");
    mVal(box, "mem", j.memTotal ? mGo(j.memTotal * der.mem / 100) : Math.round(der.mem) + " %");
    mVal(box, "rx", mTaux(der.rx));
    mVal(box, "tx", mTaux(der.tx));
    $("[data-pic]", box).textContent = mTaux(pic);
    $("[data-pic-moitie]", box).textContent = mTaux(pic / 2);
    if (mCurseur !== null) mInfo(box, mCurseur);
  }
  function mEl(parent, balise, classe, texte) {
    var e = document.createElement(balise);
    if (classe) e.className = classe;
    if (texte) e.textContent = texte;
    parent.appendChild(e);
    return e;
  }
  function mCache(box) { $("[data-info]", box).hidden = true; $("[data-curseur]", box).hidden = true; $$("[data-point]", box).forEach(function (p) { p.hidden = true; }); mCurseur = null; }
  function mInfo(box, f) { // f : position du doigt ou de la souris dans la zone, de 0 (il y a 5 min) à 1 (maintenant)
    if (!mDonnees) return;
    var t = mDonnees.fin - (1 - f) * M_FENETRE, best = null, i;
    for (i = 0; i < mDonnees.pts.length; i++) if (!best || Math.abs(mDonnees.pts[i].t - t) < Math.abs(best.t - t)) best = mDonnees.pts[i];
    var bulle = $("[data-info]", box), cur = $("[data-curseur]", box);
    if (!best || Math.abs(best.t - t) > 12000) { mCache(box); return; }
    var fx = 1 - (mDonnees.fin - best.t) / M_FENETRE;
    mCurseur = f;
    bulle.textContent = "";
    mEl(bulle, "strong", "", "À " + new Date(best.t).toLocaleTimeString("fr-FR"));
    [["cpu", "serie-cpu", "Processeur", Math.round(best.cpu) + " %"],
      ["mem", "serie-mem", "Mémoire", mDonnees.memTotal ? mGo(mDonnees.memTotal * best.mem / 100) : Math.round(best.mem) + " %"],
      ["rx", "serie-net", "Téléch.", mTaux(best.rx)],
      ["tx", "serie-net", "Envoi", mTaux(best.tx)]].forEach(function (l) {
      var ligne = mEl(bulle, "span", "metrique-ligne");
      mEl(ligne, "span", "repere " + l[1] + (l[0] === "tx" ? " pointille" : ""));
      mEl(ligne, "span", "", l[2]);
      mEl(ligne, "b", "", l[3]);
      var point = $('[data-point="' + l[0] + '"]', box), max = l[0] === "cpu" || l[0] === "mem" ? 100 : mDonnees.pic;
      point.style.left = (fx * 100).toFixed(1) + "%"; // exception : position du point mesuré
      point.style.top = (100 - Math.min(1, best[l[0]] / max) * 100).toFixed(1) + "%"; // exception : idem
      point.hidden = false;
    });
    cur.setAttribute("x1", (fx * 120).toFixed(1)); cur.setAttribute("x2", (fx * 120).toFixed(1));
    cur.hidden = false; bulle.hidden = false;
    bulle.classList.toggle("a-gauche", fx > 0.55);
    bulle.style.left = (fx * 100).toFixed(1) + "%"; // exception : la position de l'infobulle suit le point mesuré, aucune classe ne peut l'exprimer
  }
  function mPointeur(e) {
    var zone = e.target.closest && e.target.closest("[data-zone]");
    if (!zone) return;
    var r = zone.getBoundingClientRect();
    if (r.width > 0) mInfo(zone.closest("[data-metriques]"), Math.min(1, Math.max(0, (e.clientX - r.left) / r.width)));
  }
  document.addEventListener("pointermove", function (e) { if (e.pointerType === "mouse" || e.buttons) mPointeur(e); });
  document.addEventListener("pointerdown", function (e) {
    if (e.target.closest && e.target.closest("[data-zone]")) { mPointeur(e); return; }
    var box = $("[data-metriques]"); if (box) mCache(box); // un toucher ailleurs ferme l'infobulle
  });
  document.addEventListener("pointerout", function (e) {
    var zone = e.target.closest && e.target.closest("[data-zone]");
    if (zone && e.pointerType === "mouse" && !zone.contains(e.relatedTarget)) mCache(zone.closest("[data-metriques]"));
  });
  function mReprend() { // dernier état connu, tout de suite (s'il date de moins de 5 minutes)
    var box = $("[data-metriques]"), c = mCacheLit();
    if (box && c && c.points.length && Date.now() - c.points[c.points.length - 1].t < M_DUREE) mMaj(box, c);
  }
  setInterval(function () {
    var box = $("[data-metriques]");
    if (!box || document.hidden) return;
    var now = Date.now();
    if (box.getAttribute("data-pret") === "1" && now - mAt < 5000) return;
    mAt = now; box.setAttribute("data-pret", "1");
    if (mCtrl) mCtrl.abort();
    mCtrl = new AbortController();
    fetch("/activite/metriques", { signal: mCtrl.signal, credentials: "same-origin" })
      .then(function (r) { if (!r.ok) throw new Error(r.status); return r.json(); })
      .then(function (j) { mMaj(box, mFusion(j)); })
      .catch(function (err) { if (err.name !== "AbortError") M_SERIES.forEach(function (k) { mVal(box, k, "indisponible"); }); });
  }, 1000);

  // --- recherche interactive : popup alimentée au fil de l'eau ---------------------------------------------------------
  // Le serveur envoie d'abord la coque du tableau, puis un lot de lignes (ou d'erreur) à chaque réponse d'indexeur,
  // chacun terminé par <!--lot-->. Les lignes s'ajoutent et se trient à l'arrivée : on lit les premières sans attendre les autres.
  var rCtrl;
  function dernierMot(n) { return n === 0 ? "aucun résultat" : n + " résultat" + (n > 1 ? "s" : ""); }
  function recoitLot(corps, h, etat) {
    h = h.trim();
    if (!h) return;
    if (!etat.table) { // premier envoi : la coque du tableau, avec un squelette qui reste tant que des indexeurs répondent
      corps.innerHTML = h + '<div data-attente><p class="muted" data-attente-texte></p>' + squelettes(2, true) + '</div>';
      etat.table = $("table", corps); etat.erreurs = $("[data-erreurs]", corps);
      etat.attente = $("[data-attente]", corps); etat.texte = $("[data-attente-texte]", corps);
      ordonne(etat.table); majAttente(etat);
      return;
    }
    if (h.indexOf("<tr") === 0) {
      $("tbody", etat.table).insertAdjacentHTML("beforeend", h);
      ordonne(etat.table); majAttente(etat);
    } else if (etat.erreurs) {
      etat.erreurs.insertAdjacentHTML("beforeend", h);
    }
  }
  function majAttente(etat) {
    if (etat.texte) etat.texte.textContent = "Interrogation des indexeurs… " + dernierMot($$("tbody tr", etat.table).length) + " pour l'instant, les autres lignes arrivent.";
  }
  function finRecherche(corps, etat) {
    if (!etat.table) return;
    if (etat.attente) etat.attente.remove();
    if (!$("tbody tr", etat.table)) $("tbody", etat.table).innerHTML = '<tr><td colspan="9">Aucune release trouvée pour cette recherche.</td></tr>';
  }
  document.addEventListener("click", function (e) {
    var a = e.target.closest && e.target.closest("a[data-recherche]");
    var dlgR = $("#recherche-modal");
    if (!a || !dlgR || e.ctrlKey || e.metaKey || e.shiftKey || e.button !== 0) return;
    e.preventDefault();
    var corps = $("#recherche-corps"), titre = $("#recherche-titre");
    titre.textContent = a.getAttribute("data-titre") || "Recherche interactive";
    corps.innerHTML = '<p class="muted">Interrogation des indexeurs, cela peut durer une minute.</p>' + squelettes(9, true);
    ouvreFen(dlgR);
    if (rCtrl) rCtrl.abort();
    rCtrl = new AbortController();
    var ctrl = rCtrl, etat = {};
    var url = a.getAttribute("href"); url += (url.indexOf("?") < 0 ? "?" : "&") + "fragment=1";
    function echec(err) { if (err.name !== "AbortError" && ctrl === rCtrl) corps.innerHTML = '<p class="err">La recherche a échoué. Réessaie dans un instant.</p>'; }
    fetch(url, { signal: ctrl.signal, credentials: "same-origin" })
      .then(function (r) {
        if (!r.ok) throw new Error(r.status);
        if (!r.body || !window.TextDecoder) return r.text().then(function (h) { corps.innerHTML = h.split("<!--lot-->").join(""); });
        var lecteur = r.body.getReader(), decodeur = new TextDecoder(), tampon = "";
        function lis() {
          return lecteur.read().then(function (x) {
            if (ctrl !== rCtrl) return;
            if (x.done) { tampon += decodeur.decode(); recoitLot(corps, tampon, etat); finRecherche(corps, etat); return; }
            tampon += decodeur.decode(x.value, { stream: true });
            var lots = tampon.split("<!--lot-->"); tampon = lots.pop();
            lots.forEach(function (l) { recoitLot(corps, l, etat); });
            return lis();
          });
        }
        return lis();
      })
      .catch(echec);
  });

  // --- tableaux triables (clic sur l'intitulé d'une colonne) ---------------------------------------------------------
  // ordonne remet les lignes dans l'ordre voulu : la colonne choisie par un clic, sinon le tri par défaut de la recherche
  // (meilleur score, puis le plus de seeders). Les valeurs sont lues une fois, les lignes remises d'un bloc.
  function ordonne(table) {
    $$("th[data-tri]", table).forEach(function (th) { th.tabIndex = 0; });
    var body = $("tbody", table), rows = $$("tr", body), col = table.getAttribute("data-col"), items;
    if (col === null) {
      items = rows.map(function (r) { return { r: r, k: [+r.getAttribute("data-score") || 0, +r.getAttribute("data-seed") || 0] }; });
      items.sort(function (a, b) { for (var i = 0; i < 2; i++) if (a.k[i] !== b.k[i]) return b.k[i] - a.k[i]; return 0; });
    } else {
      var num = table.getAttribute("data-num") === "1", sens = +table.getAttribute("data-sens");
      items = rows.map(function (r) {
        var c = r.children[+col], v = c ? (c.getAttribute("data-v") || c.textContent) : "";
        v = num ? parseFloat(v) : v.toLowerCase();
        return { r: r, v: num && isNaN(v) ? -Infinity : v };
      });
      items.sort(function (a, b) { return (a.v < b.v ? -1 : a.v > b.v ? 1 : 0) * sens; });
    }
    var lot = document.createDocumentFragment(), filtre = table.getAttribute("data-filtre");
    items.forEach(function (it) { if (it.r.hasAttribute("data-ok")) it.r.hidden = !!filtre && it.r.getAttribute("data-ok") !== filtre; lot.appendChild(it.r); });
    body.appendChild(lot);
  }
  function tableRech(b) { return $("table", b.closest(".outils-recherche").parentNode); }
  document.addEventListener("change", function (e) { // « Afficher » de la recherche interactive
    var t = e.target;
    if (!t.matches("[data-filtre-rech]")) return;
    var table = tableRech(t);
    table.setAttribute("data-filtre", t.value);
    ordonne(table);
  });
  document.addEventListener("click", function (e) { // « Masquer les qualités hors profil » : actif ou non
    var b = e.target.closest && e.target.closest("[data-retire-masque]");
    if (b) b.setAttribute("aria-pressed", tableRech(b).toggleAttribute("data-masque"));
  });
  document.addEventListener("click", function (e) { // son tri : retoucher le critère choisi en inverse le sens
    var b = e.target.closest && e.target.closest("[data-tri-rech]");
    if (!b) return;
    var outils = b.closest(".outils-recherche"), table = tableRech(b), actif = b.classList.contains("actif");
    var sens = actif ? -b.getAttribute("data-sens") : +b.getAttribute("data-defaut");
    $$("[data-tri-rech]", outils).forEach(function (x) { x.classList.remove("actif"); x.removeAttribute("aria-current"); });
    b.classList.add("actif"); b.setAttribute("aria-current", "true"); b.setAttribute("data-sens", sens);
    table.setAttribute("data-col", b.getAttribute("data-tri-rech")); table.setAttribute("data-sens", sens); table.setAttribute("data-num", 1);
    $("[data-tri-nom]", outils).textContent = b.textContent.trim();
    b.closest("details").open = false;
    ordonne(table);
  });
  document.addEventListener("click", function (e) {
    var th = e.target.closest && e.target.closest(".table-triable th[data-tri]");
    if (!th) return;
    var table = th.closest("table"), idx = Array.prototype.indexOf.call(th.parentNode.children, th);
    var asc = th.getAttribute("aria-sort") !== "ascending";
    $$("th[data-tri]", table).forEach(function (x) { x.setAttribute("aria-sort", "none"); });
    th.setAttribute("aria-sort", asc ? "ascending" : "descending");
    table.setAttribute("data-col", idx); table.setAttribute("data-sens", asc ? 1 : -1); table.setAttribute("data-num", th.getAttribute("data-tri") === "num" ? 1 : 0);
    ordonne(table);
  });

  document.addEventListener("keydown", function (e) {
    if ((e.key === "Enter" || e.key === " ") && e.target.matches && e.target.matches(".table-triable th[data-tri]")) { e.preventDefault(); e.target.click(); }
  });

  // --- bandeau d'onglets défilant : l'onglet actif est ramené au centre ----------------------------------------
  function defileX(racine) {
   $$(".defile-x", racine).forEach(function (n) {
    var a = $("[aria-current]", n);
    if (a) n.scrollLeft = a.offsetLeft - (n.clientWidth - a.offsetWidth) / 2;
    // fondu et flèche du côté où il reste des onglets hors de vue
    var suites = function () {
      n.classList.toggle("suite-gauche", n.scrollLeft > 2);
      n.classList.toggle("suite-droite", n.scrollLeft + n.clientWidth < n.scrollWidth - 2);
    };
    if (!n.suites) n.addEventListener("scroll", suites, { passive: true });
    n.suites = suites;
    suites();
   });
  }
  window.addEventListener("resize", function () { $$(".defile-x").forEach(function (n) { if (n.suites) n.suites(); }); });

  // --- infobulles : title="…" devient une bulle visible au survol et au focus clavier ---------------------------------
  // Jamais au toucher ni sur un écran de téléphone : sauf le détail
  // d'un score ou les motifs d'un rejet (data-etiquettes), ouverts et refermés au toucher.
  // Sans positionnement par ancre CSS, on garde l'infobulle native du navigateur (attribut title).
  if (HTMLElement.prototype.hasOwnProperty("popover")) {
    var bulle = document.createElement("div"), cible = null;
    bulle.className = "bulle"; bulle.setAttribute("popover", "manual"); bulle.setAttribute("role", "tooltip"); bulle.id = "bulle";
    function prepare(el) { // déplace title vers data-bulle (sinon l'infobulle native s'afficherait aussi)
      var t = el.getAttribute("title");
      if (t === null) return;
      el.setAttribute("data-bulle", t); el.removeAttribute("title");
      if (!el.getAttribute("aria-label") && !el.textContent.trim()) el.setAttribute("aria-label", t);
    }
    function rogne(el) { // data-bulle-rogne : bulle seulement si le libellé est masqué ou coupé
      var x = el.querySelector("span") || el;
      return x.offsetWidth === 0 || x.scrollWidth > x.clientWidth;
    }
    function redit(el, t) { // bulle inutile : elle répète ce que l'élément affiche déjà en toutes lettres
      if (el.hasAttribute("data-bulle-rogne")) return false;
      var n = function (x) { return x.toLowerCase().replace(/[\s.…:]+/g, " ").trim(); }, vu = n(el.textContent || "");
      return vu !== "" && (vu === n(t) || vu.indexOf(n(t)) >= 0);
    }
    function cache() {
      if (!cible) return;
      cible.removeAttribute("aria-describedby"); cible = null;
      if (bulle.matches(":popover-open")) bulle.hidePopover();
    }
    function montre(el) {
      if (el === cible) return;
      cache();
      var t = el.getAttribute("data-bulle");
      if (!t || (el.hasAttribute("data-bulle-rogne") && !rogne(el)) || redit(el, t)) return;
      cible = el; bulle.textContent = t;
      if (el.hasAttribute("data-etiquettes")) { // une étiquette par ligne
        var liste = document.createElement("span"); liste.className = "etiquettes";
        t.split("\n").forEach(function (l) {
          var e = document.createElement("span"); e.className = "badge" + (el.getAttribute("data-etiquettes") || / - -\d+$/.test(l) ? " err" : " ok"); e.textContent = l; liste.appendChild(e);
        });
        bulle.textContent = ""; bulle.appendChild(liste);
      }
      (el.closest("dialog[open]") || document.body).appendChild(bulle);
      el.setAttribute("aria-describedby", "bulle");
      bulle.showPopover();
      place(el);
    }
    function place(el) { // au-dessus de l'élément, en dessous s'il n'y a pas la place ; centrée, sans sortir de l'écran
      var a = el.getBoundingClientRect(), b = bulle.getBoundingClientRect(), m = parseFloat(getComputedStyle(bulle).marginTop) || 0;
      var haut = a.top - b.height - m * 2 >= 0 ? a.top - b.height - m * 2 : a.bottom;
      var gauche = Math.min(Math.max(a.left + (a.width - b.width) / 2, m), window.innerWidth - b.width - m) - m;
      bulle.style.top = haut + "px"; bulle.style.left = gauche + "px"; // exception : la position d'une infobulle dépend de l'élément survolé, aucune classe ne peut l'exprimer
    }
    function trouve(e) {
      var el = e.target.closest && e.target.closest("[title], [data-bulle]");
      if (el) prepare(el);
      return el;
    }
    var etroit = window.matchMedia("(max-width: 639px)"), tactile = false;
    function sans() { return etroit.matches || tactile; }
    var defile = 0;
    document.addEventListener("scroll", function () { defile = Date.now() + 200; }, { passive: true, capture: true });
    document.addEventListener("pointerover", function (e) { tactile = e.pointerType !== "mouse"; if (sans()) return; if (Date.now() < defile) return; var el = trouve(e); if (el) montre(el); else cache(); });
    document.addEventListener("focusin", function (e) { if (sans()) return; var el = trouve(e); if (el && el.matches(":focus-visible")) montre(el); });
    document.addEventListener("focusout", cache);
    document.addEventListener("keydown", function (e) { if (e.key === "Escape") cache(); });
    document.addEventListener("scroll", cache, { passive: true, capture: true });
    document.addEventListener("click", function (e) {
      var s = e.target.closest && e.target.closest("[data-etiquettes]"), ouverte = s === cible;
      tactile = e.pointerType !== "mouse"; cache();
      if (s && sans() && !ouverte) { prepare(s); montre(s); }
    });
  }

  // --- sélection multiple : <form data-lot>, cases form="…", case d'en-tête data-lot-tout="…" ----------------------------
  function lotCases(fid) { return $$('input[type=checkbox][name=id][form="' + fid + '"]'); }
  function lotMaj() {
    $$("form[data-lot]").forEach(function (f) {
      var fid = f.getAttribute("id"); // pas f.id : les cases name="id" masquent la propriété du formulaire
      var c = lotCases(fid), n = c.filter(function (x) { return x.checked; }).length, compte = $("[data-lot-compte]", f);
      f.hidden = n === 0;
      if (compte) compte.textContent = n + (n > 1 ? " sélectionnés" : " sélectionné");
      $$('[data-lot-tout="' + fid + '"]').forEach(function (t) { t.checked = n > 0 && n === c.length; t.indeterminate = n > 0 && n < c.length; });
    });
  }
  var lotDernier = null;
  // Longue liste : la suite arrive 50 par 50 à l'approche du bas, ou d'un coup pour tout cocher. L'adresse demandée donne la
  // liste depuis le début : seuls les éléments en plus sont ajoutés.
  var enSuite, guette = window.IntersectionObserver && new IntersectionObserver(function (l) { if (l.some(function (x) { return x.isIntersecting; })) suite(); }, { rootMargin: "1200px" });
  function veille() { var a = $("[data-suite]"); if (guette) { guette.disconnect(); if (a) guette.observe(a); } }
  function suite(toute) {
    var a = $("[data-suite]");
    if (enSuite) return toute ? enSuite.then(function () { return suite(true); }) : enSuite;
    if (!a) return Promise.resolve();
    a.className = "suite charge";
    enSuite = demande(toute ? a.getAttribute("href").replace(/page=\d+/, "page=9999") : a.getAttribute("href")).then(function (r) {
      if (!a.isConnected) return;
      if (r.classique) throw 0;
      note(r.doc);
      var l = $("[data-liste]", principal), b = $("[data-suite]", r.doc), lot = $("#lot [name=retour]");
      $$("[data-liste] > *", r.doc).slice(l.children.length).forEach(function (n) { l.appendChild(n); });
      if (lot) lot.value = $("#lot [name=retour]", r.doc).value;
      if (b) a.replaceWith(b); else a.remove();
      veille(); lotMaj();
    }).catch(function () { a.className = "suite btn btn-secondaire echec"; a.textContent = "Chargement impossible. Réessayer"; }).then(function () { enSuite = null; });
    return enSuite;
  }
  // Appui long sur une affiche (écran tactile) : elle est cochée, et le toucher qui se termine n'ouvre pas sa fiche.
  var appuiLong, coche = false;
  document.addEventListener("pointerdown", function (e) {
    var a = e.pointerType === "touch" && !document.body.matches(".lecture") && e.target.closest("#bibliotheque .affiche");
    coche = false; clearTimeout(appuiLong);
    if (a) appuiLong = setTimeout(function () { var c = $("input", a); c.checked = !c.checked; coche = true; lotMaj(); if (navigator.vibrate) navigator.vibrate(10); }, 450);
  }, { passive: true });
  ["pointerup", "pointercancel"].forEach(function (n) { document.addEventListener(n, function () { clearTimeout(appuiLong); }, { passive: true }); });
  ["click", "contextmenu"].forEach(function (n) { document.addEventListener(n, function (e) { if (coche) { e.preventDefault(); e.stopPropagation(); if (n === "click") coche = false; } }, true); });
  document.addEventListener("click", function (e) { // Maj+clic : coche (ou décoche) toutes les cases entre la précédente et celle-ci
    var t = e.target;
    if (t.closest && t.closest("[data-suite]")) { e.preventDefault(); suite(); }
    if (t.closest && t.closest("[data-lot-vide]")) { $$("input[name=id]:checked").forEach(function (x) { x.checked = false; }); lotMaj(); }
    if (!(t.matches && t.matches("input[type=checkbox][name=id][form]"))) return;
    var c = lotCases(t.getAttribute("form")), a = c.indexOf(lotDernier), b = c.indexOf(t);
    if (e.shiftKey && a >= 0 && b >= 0 && a !== b) {
      for (var k = Math.min(a, b); k <= Math.max(a, b); k++) c[k].checked = t.checked;
      var sel = window.getSelection && window.getSelection(); if (sel) sel.removeAllRanges();
    }
    lotDernier = t; lotMaj();
  });
  document.addEventListener("change", function (e) {
    var t = e.target;
    if (!t.matches) return;
    if (t.matches("[data-lot-tout]")) { var v = t.checked; if (v) t.parentNode.classList.add("attend"); (v ? suite(true) : Promise.resolve()).then(function () { t.parentNode.classList.remove("attend"); lotCases(t.getAttribute("data-lot-tout")).forEach(function (x) { x.checked = v; }); lotDernier = null; lotMaj(); }); }
    else if (t.matches("input[name=id][form]")) lotMaj();
  });
  window.addEventListener("pageshow", lotMaj);

  // --- bloc partiel (data-partiel) : tri et pagination sans recharger la page ----------------------------------------
  // Le lien reste un vrai lien : on charge la même page en arrière-plan et on ne remplace que le bloc.
  var pCtrl, rang = (history.state || {}).n || 0; // rang : place dans l'historique, pour savoir si l'on recule
  function partiel(url, pousse) {
    var bloc = $("[data-partiel]");
    if (!bloc || !bloc.id) { location.href = url; return; }
    if (pCtrl) pCtrl.abort();
    pCtrl = new AbortController();
    demarre(); bloc.setAttribute("aria-busy", "true");
    fetch(url, { signal: pCtrl.signal, credentials: "same-origin" })
      .then(function (r) { if (r.redirected && r.url.indexOf("/login") >= 0) location.reload(); if (!r.ok) throw new Error(r.status); return r.text(); })
      .then(function (h) {
        if (!bloc.isConnected) return; // on a changé de page entre-temps
        var doc = new DOMParser().parseFromString(h, "text/html"), neuf = doc.getElementById(bloc.id);
        if (!neuf) throw new Error("bloc absent");
        var f = document.activeElement, champ = f && bloc.contains(f) && f.type === "search" && f.name;
        bloc.innerHTML = neuf.innerHTML; bloc.removeAttribute("aria-busy");
        var n = champ && $('input[type=search][name="' + champ + '"]', bloc);
        if (n) { n.value = f.value; n.focus(); } // le filtre garde le curseur pendant qu'on tape
        if (!champ && !calme()) $$(":scope > :not(.tabs, .entete, .barre-file, .barre-lot, dialog)", bloc).forEach(function (x) { x.animate([{ opacity: 0, transform: "translateY(12px)" }, {}], { duration: 260, easing: "cubic-bezier(.16,1,.3,1)" }); });
        if (pousse) history.pushState({ n: ++rang }, "", url);
        note(doc);
        lotDernier = null; lotMaj(); veille(); defileX(bloc); etapes(bloc); termine();
      })
      .catch(function (err) { if (err.name !== "AbortError") location.href = url; });
  }
  // Liens du bloc : tri, pagination, onglets ; et, si le bloc porte data-partiel="liens", tout lien vers la même page
  // (précédent / suivant / vues du calendrier, Série / Film…). Un lien vers une autre page charge cette page normalement.
  document.addEventListener("click", function (e) {
    var a = e.target.closest && e.target.closest("[data-partiel] a[href]");
    if (!a || e.ctrlKey || e.metaKey || e.shiftKey || e.button !== 0 || a.target || a.hasAttribute("download")) return;
    var bloc = a.closest("[data-partiel]"), u;
    try { u = new URL(a.href, location.href); } catch (err) { return; }
    var memePage = u.origin === location.origin && u.pathname === location.pathname;
    if (!(a.matches("a.tri, nav.tabs a, p.tabs a") || (bloc.getAttribute("data-partiel") === "liens" && memePage))) return;
    e.preventDefault();
    partiel(u.pathname + u.search, true);
  });
  // Formulaire de filtre (méthode GET) dans le bloc : on envoie les mêmes paramètres, mais on ne remplace que le bloc.
  document.addEventListener("submit", function (e) {
    var f = e.target;
    if (!f.closest || !f.closest("[data-partiel]") || (f.getAttribute("method") || "get").toLowerCase() !== "get" || e.defaultPrevented) return;
    var u = new URL(f.getAttribute("action") || location.pathname, location.href);
    if (u.origin !== location.origin || u.pathname !== location.pathname) return;
    e.preventDefault();
    u.search = new URLSearchParams(new FormData(f)).toString();
    partiel(u.pathname + u.search, true);
  });
  // Action (POST) dans le bloc : on l'envoie en arrière-plan et seul le bloc est actualisé, sans recharger la page.
  // Si le serveur renvoie ailleurs que sur la page actuelle, on y va normalement.
  document.addEventListener("submit", function (e) {
    var f = e.target, bloc = f.closest && f.closest("[data-partiel]");
    if (!bloc || !bloc.id || e.defaultPrevented || f.dataset.suivi !== undefined || (f.getAttribute("method") || "").toLowerCase() !== "post" || f.closest("dialog")) return;
    e.preventDefault();
    var corps = new URLSearchParams(new FormData(f)), b = e.submitter;
    if (b && b.name) corps.set(b.name, b.value);
    if (/retirer$/.test(f.action) && f.closest("tr")) f.closest("tr").classList.add("retire");
    bloc.setAttribute("aria-busy", "true");
    fetch(b && b.getAttribute("formaction") || f.getAttribute("action"), { method: "POST", body: corps, credentials: "same-origin" })
      .then(function (r) {
        var u = new URL(r.url);
        if (!bloc.isConnected) return; // on a changé de page entre-temps
        if (!r.ok || u.pathname !== location.pathname) { location.href = r.url; return; }
        return r.text().then(function (h) {
          if (!bloc.isConnected) return;
          var doc = new DOMParser().parseFromString(h, "text/html"), neuf = doc.getElementById(bloc.id);
          if (!neuf) { location.href = r.url; return; }
          bloc.innerHTML = neuf.innerHTML; bloc.removeAttribute("aria-busy");
          $$(".flash", doc).forEach(annonce);
          $$(".flash", bloc).forEach(function (m) { m.remove(); });
          note(doc);
          lotDernier = null; lotMaj(); veille(); defileX(bloc); etapes(bloc); termine();
        });
      })
      .catch(function () { bloc.removeAttribute("aria-busy"); delete f.dataset.envoye; termine(); toast("Échec de l'envoi. Vérifiez la connexion.", true); });
  });

  // --- colonnes redimensionnables (souris) : largeurs gardées tant que la page n'est pas rechargée --------------------
  var largeurs = {};
  function colonnes() {
    var bloc = $("#activite");
    if (!bloc || bloc.colonnes || !matchMedia("(pointer: fine) and (min-width: 1024px)").matches) return;
    function applique(table, l) {
      $$("thead th", table).forEach(function (th, i) { th.setAttribute("width", l[i]); });
      table.classList.add("colonnes-figees");
    }
    // Une colonne ne descend jamais sous la largeur de son titre (sans titre visible : sa largeur du moment).
    function mini(th, actuelle) {
      var t = th.firstChild;
      if (!t || t.nodeType !== 3) return actuelle;
      var r = document.createRange(), c = getComputedStyle(th);
      r.selectNode(t);
      return Math.ceil(r.getBoundingClientRect().width + parseFloat(c.paddingLeft) + parseFloat(c.paddingRight)) + 4;
    }
    function equipe() {
      var table = $("table", bloc), ths = table ? $$("thead th", table) : [];
      if (!ths.length || $(".poignee", table)) return;
      var cle = ths.map(function (t) { return t.textContent.trim(); }).join("|");
      if (largeurs[cle]) applique(table, largeurs[cle]);
      ths.slice(0, -1).forEach(function (th, i) {
        var p = document.createElement("span");
        p.className = "poignee";
        p.setAttribute("aria-hidden", "true");
        th.classList.add("redimensionnable");
        th.appendChild(p);
        p.addEventListener("click", function (e) { e.stopPropagation(); }); // élargir n'est pas trier
        p.addEventListener("pointerdown", function (e) {
          e.preventDefault();
          var l = ths.map(function (t) { return Math.round(t.getBoundingClientRect().width); }), x = e.clientX, w = l[i];
          p.setPointerCapture(e.pointerId);
          th.classList.add("redim");
          var v = l[i + 1], minG = mini(th, w), minD = mini(ths[i + 1], v);
          p.onpointermove = function (ev) { // ce que la colonne gagne, sa voisine le rend : le tableau garde sa largeur
            var d = Math.max(Math.min(0, minG - w), Math.min(Math.max(0, v - minD), ev.clientX - x));
            l[i] = w + d; l[i + 1] = v - d; largeurs[cle] = l; applique(table, l);
          };
          p.onpointerup = p.onpointercancel = function () { p.onpointermove = null; th.classList.remove("redim"); };
        });
      });
    }
    bloc.colonnes = true;
    new MutationObserver(equipe).observe(bloc, { childList: true, subtree: true });
    equipe();
  }

  document.addEventListener("click", function (e) { // champ « langues » : choisir ou retirer
    var b = e.target.closest && e.target.closest("button[data-langue]");
    if (!b) return;
    var r = b.closest("[data-langues]"), id = b.getAttribute("data-langue"), c = $('input[value="' + id + '"]', r);
    c.checked = !c.checked;
    $$('[data-langue="' + id + '"]', r).forEach(function (x) { x.hidden = x.classList.contains("langue-puce") !== c.checked; });
  });

  // --- « Résoudre » : tout cocher, et listes d'épisodes remplies à la première ouverture (un animé en compte des milliers)
  function remplitEpisodes(sel) {
    var modele = sel.form && sel.form.querySelector("template[data-episodes]");
    if (!modele || sel.hasAttribute("data-rempli")) return;
    sel.setAttribute("data-rempli", "");
    var choisi = sel.value, groupes = {}, f = document.createDocumentFragment(), vu = false;
    modele.content.querySelectorAll("option").forEach(function (o) {
      var s = o.getAttribute("data-saison"), g = groupes[s];
      if (!g) { g = groupes[s] = document.createElement("optgroup"); g.label = s; f.appendChild(g); }
      var c = o.cloneNode(true); if (c.value === choisi) { c.selected = vu = true; } g.appendChild(c);
    });
    var tete = sel.options[0];
    sel.textContent = "";
    if (tete && !vu) sel.appendChild(tete); // aucun choix, ou fichier à plusieurs épisodes
    sel.appendChild(f);
    sel.value = choisi;
  }
  ["pointerdown", "focusin"].forEach(function (ev) {
    document.addEventListener(ev, function (e) { var s = e.target.closest && e.target.closest("select[data-episode], select[data-depart]"); if (s) remplitEpisodes(s); }, true);
  });
  document.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-tout-cocher]");
    if (!b) return;
    var cases = $$("input[type=checkbox][name^=importer_]", b.form), tout = !cases.every(function (c) { return c.checked; });
    cases.forEach(function (c) { // une ligne sans épisode ferait refuser tout l'envoi
      c.checked = tout && !!c.closest("li").querySelector("select").value;
    });
    b.querySelector("span").textContent = tout ? "Tout décocher" : "Tout cocher";
  });

  // tous les fichiers, triés par nom, sur des épisodes qui se suivent à partir de celui choisi
  document.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-associer]");
    if (!b) return;
    var lignes = $$(".associations li", b.form), nom = function (li) { return $("input[name=fichier]", li).value; };
    lignes.sort(function (x, y) { return nom(x).localeCompare(nom(y), "fr", { numeric: true }); });
    var codes = $$("option", $("template[data-episodes]", b.form).content).map(function (o) { return o.value; });
    var debut = codes.indexOf($("select[data-depart]", b.form).value), suite = codes.slice(debut, debut + lignes.length);
    if (b.getAttribute("data-associer") < 0) suite.reverse();
    lignes.forEach(function (li, k) {
      li.parentNode.appendChild(li); // la liste se range dans l'ordre associé
      var sel = $("select", li);
      remplitEpisodes(sel);
      sel.value = suite[k] || "";
      $("input[type=checkbox]", li).checked = !!suite[k];
      sel.dispatchEvent(new Event("change", { bubbles: true }));
    });
  });

  // un autre épisode choisi : la pastille et la note décrivent celui-là
  document.addEventListener("change", function (e) {
    var sel = e.target;
    if (!sel.matches || !sel.matches("select[data-episode]")) return;
    var li = sel.closest("li"), o = sel.options[sel.selectedIndex], actuel = o && o.getAttribute("data-actuel");
    li.querySelector("[data-deja]").hidden = !actuel;
    li.querySelector("[data-note]").textContent = !sel.value ? "" : actuel ? "Fichier en place : " + actuel : "Épisode sans fichier : il sera ajouté";
  });

  // --- tâches planifiées : la barre de progression avance sans recharger ------------------------------------------------
  setInterval(function () {
    var bloc = $("#taches-table");
    if (!bloc || document.hidden || $("dialog[open]") || bloc.contains(document.activeElement)) return;
    fetch(location.pathname, { signal: AbortSignal.timeout(20000), credentials: "same-origin", cache: "no-store" })
      .then(function (r) { return r.ok && !r.redirected ? r.text() : ""; })
      .then(function (h) {
        var neuf = $("#taches-table", new DOMParser().parseFromString(h, "text/html"));
        if (neuf && bloc.isConnected && !$("dialog[open]") && bloc.innerHTML !== neuf.innerHTML) bloc.innerHTML = neuf.innerHTML;
      })
      .catch(function () {});
  }, 3000);

  // --- Activité : une seule relecture de la page met à jour les pastilles, la recherche des manquants et la file ----------
  // Toutes les 5 secondes (2,5 pendant un import). On saute un tour si l'onglet est caché, si une fenêtre est ouverte ou si
  // l'on change d'onglet ; une requête lente (qBittorrent surchargé) n'est pas doublée par la suivante.
  var qDernier = 0, qEnCours = false;
  setInterval(function () {
    var bloc = $("#activite"), adresse = location.pathname + location.search;
    function occupe() { return !bloc.isConnected || document.hidden || bloc.getAttribute("aria-busy") === "true" || $("dialog[open]") || location.pathname + location.search !== adresse; }
    if (!bloc || occupe() || qEnCours || (!$(".table-wrap .badge.import", bloc) && Date.now() - qDernier < 4500)) return;
    qEnCours = true; qDernier = Date.now();
    fetch(adresse, { signal: AbortSignal.timeout(20000), credentials: "same-origin", cache: "no-store" })
      .then(function (r) { if (r.redirected && r.url.indexOf("/login") >= 0) location.reload(); if (!r.ok) throw new Error(r.status); return r.text(); })
      .then(function (h) {
        var neuf = $("#activite", new DOMParser().parseFromString(h, "text/html"));
        if (!neuf || occupe()) return;
        [".tabs a", ".menu-tri-liste[aria-label='Filtrer la file'] a", "[data-manquants]"].forEach(function (sel) {
          var avant = $$(sel, bloc), apres = $$(sel, neuf);
          if (avant.length !== apres.length) return;
          avant.forEach(function (a, i) { if (a.innerHTML !== apres[i].innerHTML && a !== document.activeElement) a.innerHTML = apres[i].innerHTML; });
        });
        majFile(bloc, neuf);
      })
      .catch(function () { /* au prochain tour */ })
      .then(function () { qEnCours = false; });
  }, 2500);
  // Seul le tableau de la file est touché : ni pendant une confirmation (focus), ni pendant qu'on élargit une colonne, ni
  // pendant une sélection (les lignes pourraient changer de place).
  function majFile(bloc, neuf) {
    var cur = $(".table-wrap", bloc), nb = $(".table-wrap", neuf), actif = $(".tabs [aria-current]", bloc);
    if (!cur || !nb || !actif || actif.getAttribute("href").indexOf("onglet=") >= 0) return; // seulement l'onglet « File d'attente »
    if (cur.contains(document.activeElement) || $(".redim, input[name=id]:checked", cur) || cur.innerHTML === nb.innerHTML) return;
    // Mise à jour cellule par cellule : une cellule inchangée n'est pas touchée, donc l'affiche (image) ne se recharge pas
    // et ne scintille pas. Si la structure du tableau a changé (ligne ajoutée ou retirée), on remplace le tout.
    var lc = $$("tbody tr", cur), ln = $$("tbody tr", nb), memeForme = lc.length === ln.length;
    for (var i = 0; memeForme && i < lc.length; i++) memeForme = lc[i].children.length === ln[i].children.length;
    if (!memeForme) { cur.innerHTML = nb.innerHTML; return; }
    lc.forEach(function (tr, i) {
      Array.prototype.forEach.call(tr.children, function (td, j) {
        var autre = ln[i].children[j];
        if (td.innerHTML !== autre.innerHTML) td.innerHTML = autre.innerHTML;
        if (td.className !== autre.className) td.className = autre.className;
      });
    });
  }

  // --- formulaire à étapes (data-etapes) : une étape visible, fil des étapes en tête ------------------------------------
  // Chaque <section data-etape="Titre court"> est une étape. Sans script, toutes les étapes s'affichent à la suite.
  function etapes(racine) {
    $$("form[data-etapes]", racine).forEach(function (form) {
      var pas = $$("[data-etape]", form), envoi = $("button[type=submit]", form);
      if (pas.length < 2 || !envoi || form.dataset.etapesPret) return;
      form.dataset.etapesPret = "1";
      var fil = document.createElement("ol"), cur = 0;
      fil.className = "etapes-fil"; fil.setAttribute("aria-label", "Étapes");
      pas.forEach(function (p, n) {
        var li = document.createElement("li"), b = document.createElement("button");
        b.type = "button";
        var nom = document.createElement("span"); nom.textContent = p.getAttribute("data-etape"); b.appendChild(nom);
        b.addEventListener("click", function () { va(n); });
        li.appendChild(b); fil.appendChild(li);
      });
      pas[0].parentNode.insertBefore(fil, pas[0]);
      function bouton(texte, icone, apres) {
        var b = document.createElement("button"), use = $("use[href*='icones']"), ns = "http://www.w3.org/2000/svg";
        b.type = "button"; b.textContent = texte; envoi.parentNode.insertBefore(b, envoi);
        if (use) {
          var svg = document.createElementNS(ns, "svg"), u = document.createElementNS(ns, "use");
          svg.setAttribute("class", "icone"); svg.setAttribute("aria-hidden", "true"); u.setAttribute("href", use.getAttribute("href").split("#")[0] + "#" + icone);
          svg.appendChild(u); b.insertBefore(svg, apres ? null : b.firstChild);
        }
        return b;
      }
      var prec = bouton("Précédent", "retour"), suiv = bouton("Suivant", "deplier", true);
      prec.className = "btn-secondaire"; prec.setAttribute("data-precedent", "");
      function valide() { // les champs de l'étape en cours doivent être valides avant d'avancer
        return $$("input, select, textarea", pas[cur]).every(function (c) { return c.reportValidity(); });
      }
      function va(n) {
        if (n > cur && !valide()) return;
        cur = n;
        pas.forEach(function (p, k) { p.hidden = k !== cur; });
        $$("li", fil).forEach(function (li, k) {
          li.className = k < cur ? "faite" : k === cur ? "courante" : "";
          if (k === cur) li.firstChild.setAttribute("aria-current", "step"); else li.firstChild.removeAttribute("aria-current");
        });
        var corps = form.closest(".fenetre-corps") || $(".fenetre-corps", form); if (corps) corps.scrollTop = 0; // chaque étape s'ouvre en haut
        prec.hidden = cur === 0; suiv.hidden = cur === pas.length - 1; envoi.hidden = cur !== pas.length - 1;
      }
      prec.addEventListener("click", function () { va(cur - 1); });
      suiv.addEventListener("click", function () { va(cur + 1); });
      form.addEventListener("keydown", function (e) { // Entrée dans un champ : étape suivante plutôt qu'envoi prématuré
        if (e.key === "Enter" && e.target.tagName === "INPUT" && cur < pas.length - 1) { e.preventDefault(); va(cur + 1); }
      });
      form.addEventListener("invalid", function (e) { // envoi refusé par un champ d'une autre étape : on y revient
        var k = pas.indexOf(e.target.closest("[data-etape]"));
        if (k >= 0 && k !== cur) { cur = pas.length; va(k); }
      }, true);
      form.addEventListener("rouvre", function () { va(0); });
      va(0);
    });
  }
  function abandonne(d) { // fermer une fenêtre ou quitter la page abandonne la saisie
    $$("input, select, textarea", d).forEach(function (c) {
      if (c.name === "multi_lang") { if (c.checked !== c.defaultChecked) $('[data-langue="' + c.value + '"]', d).click(); }
      else if (c.type === "checkbox" || c.type === "radio") c.checked = c.defaultChecked;
      else if (c.options) { c.selectedIndex = 0; $$("option", c).forEach(function (o) { if (o.defaultSelected) o.selected = true; }); }
      else if (c.type !== "hidden") c.value = c.type === "file" ? "" : c.defaultValue;
    });
    $$("details.menu-tri", d).forEach(function (m) { m.open = false; });
    $$(".heure", d).forEach(function (h, i) { h.toggleAttribute("data-libre", i > 0 && !$("input", h).value); });
    $$("form[data-etapes]", d).forEach(function (f) { f.dispatchEvent(new Event("rouvre")); });
  }
  document.addEventListener("close", function (e) {
    if (e.target.id === "recherche-modal" && rCtrl) rCtrl.abort();
    abandonne(e.target);
  }, true);

  // --- fenêtre distante : <a data-fenetre data-titre="…"> ouvre la page liée dans une fenêtre (fragment HTML) -----------
  var fCtrl, dF = $("#fenetre-distante"), fCorps = $("#fenetre-distante-corps");
  function fenetre(url, titre, large, haute) {
    if (!dF || !dF.showModal) { location.href = url; return; }
    dF.classList.toggle("fenetre-tres-large", !!large); // data-large : contenu à deux colonnes de texte long
    dF.classList.toggle("fenetre-haute", !!haute); // data-haute : la fenêtre a sa taille dès l'ouverture
    if (titre) $("#fenetre-distante-t").textContent = titre;
    fCorps.innerHTML = squelettes(6);
    ouvreFen(dF);
    if (fCtrl) fCtrl.abort();
    fCtrl = new AbortController();
    dF.dataset.url = url;
    fetch(url + (url.indexOf("?") < 0 ? "?" : "&") + "fragment=1", { signal: fCtrl.signal, credentials: "same-origin" })
      .then(function (r) { if (r.redirected && r.url.indexOf("/login") >= 0) location.reload(); if (!r.ok) throw new Error(r.status); return r.text(); })
      .then(function (h) { fCorps.innerHTML = h; etapes(fCorps); fCorps.scrollTop = 0; })
      .catch(function (err) { if (err.name !== "AbortError") fCorps.innerHTML = '<p class="err">Chargement impossible. Réessaie dans un instant.</p>'; });
  }
  document.addEventListener("click", function (e) {
    var a = e.target.closest && e.target.closest("a[data-fenetre]");
    if (!a || e.ctrlKey || e.metaKey || e.shiftKey || e.button !== 0) return;
    e.preventDefault();
    fenetre(a.getAttribute("href"), a.getAttribute("data-titre") || a.textContent.trim(), a.hasAttribute("data-large"), a.hasAttribute("data-haute"));
  });
  if (dF) dF.addEventListener("close", function () { if (fCtrl) fCtrl.abort(); setTimeout(function () { if (!dF.open) fCorps.innerHTML = ""; }, 250); });
  // Retour d'une action lancée depuis une fenêtre : ?ouvre=<lien> la rouvre, puis l'adresse est nettoyée.
  function rouvre() {
    var p = new URLSearchParams(location.search), o = p.get("ouvre");
    if (!o && !p.has("m")) return;
    p.delete("ouvre"); p.delete("m");
    var q = p.toString();
    history.replaceState(history.state, "", location.pathname + (q ? "?" + q : "") + location.hash);
    if (!o) return;
    var lien = $$("a[data-fenetre]").filter(function (a) { return a.getAttribute("href") === o; })[0];
    if (lien) fenetre(o, lien.getAttribute("data-titre") || lien.textContent.trim(), lien.hasAttribute("data-large"), lien.hasAttribute("data-haute"));
  }

  // --- liste défilante (data-defile) : fondu en haut et en bas tant qu'il reste des éléments à voir ---------------------
  function fondus(el) {
    if (el.classList.contains("sans-fondu")) return; // un masque sur un très long contenu défilant se repeint à chaque image : pas de fondu pour la recherche
    el.classList.toggle("fondu-haut", el.scrollTop > 2);
    el.classList.toggle("fondu-bas", el.scrollTop + el.clientHeight < el.scrollHeight - 2);
  }
  // Vaut aussi pour le corps des fenêtres, y compris celles dont le contenu arrive après coup.
  var defilants = "[data-defile], .fenetre-corps";
  function tousFondus() { $$(defilants).forEach(fondus); }
  document.addEventListener("scroll", function (e) {
    var t = e.target;
    if (t && t.matches && t.matches(defilants)) fondus(t);
  }, { capture: true, passive: true });
  window.addEventListener("resize", tousFondus);
  window.addEventListener("load", tousFondus);
  if (window.MutationObserver) {
    var attente = 0;
    new MutationObserver(function () {
      if (attente) return;
      attente = requestAnimationFrame(function () { attente = 0; tousFondus(); });
    }).observe(document.body, { subtree: true, childList: true, attributes: true, attributeFilter: ["open", "hidden"] });
  }
  tousFondus();

  // --- bascule de thème ---------------------------------------------------------------------------------------------
  document.addEventListener("click", function (e) {
      if (!e.target.closest || !e.target.closest("[data-theme-bascule]")) return;
      var cur = document.documentElement.getAttribute("data-theme") ||
        (matchMedia("(prefers-color-scheme: dark)").matches ? "sombre" : "clair");
      var n = cur === "sombre" ? "clair" : "sombre";
      document.documentElement.setAttribute("data-theme", n); couleurBarre();
      try { localStorage.setItem("mh-theme", n); } catch (err) {}
  });

  // --- bloc qui se met à jour seul (data-actualise="secondes") : un calcul en cours côté serveur ----------------------
  // Le serveur pose l'attribut tant que le résultat n'est pas prêt ; le bloc est relu jusqu'à ce qu'il disparaisse.
  var essais = 0;
  function relit() {
    var bloc = $("[data-actualise][id]");
    if (!bloc || bloc.attendu || essais++ > 60) return;
    bloc.attendu = true;
    setTimeout(function () {
      bloc.attendu = false;
      if (!bloc.isConnected) return; // on a changé de page : la relecture reprend quand elle revient à l'écran
      if (document.hidden) { relit(); return; }
      fetch(location.pathname + location.search, { credentials: "same-origin" })
        .then(function (r) { if (r.redirected && r.url.indexOf("/login") >= 0) location.reload(); if (!r.ok) throw new Error(r.status); return r.text(); })
        .then(function (h) {
          var neuf = new DOMParser().parseFromString(h, "text/html").getElementById(bloc.id);
          if (neuf && bloc.isConnected) bloc.replaceWith(neuf);
          relit();
        })
        .catch(function () { relit(); });
    }, (parseInt(bloc.getAttribute("data-actualise"), 10) || 4) * 1000);
  }

  // --- images : elles apparaissent en fondu une fois chargées ------------------------------------------------------------
  // La classe « js » n'est posée qu'ici : sans ce script, les images restent simplement visibles.
  var IMAGES = ".affiche-image > img, .agenda-image > img";
  function imageVue(e) { if (e.target.matches && e.target.matches(IMAGES)) e.target.classList.add("vue"); }
  document.addEventListener("load", imageVue, true);
  document.addEventListener("error", imageVue, true);

  // --- mise en route d'une page : au chargement, puis à chaque page affichée sans recharger -----------------------------
  // Chaque fonction peut être rappelée sur une page déjà équipée.
  function equipePage() {
    $$(IMAGES).forEach(function (i) { if (i.complete) i.classList.add("vue"); });
    document.documentElement.classList.add("js");
    $$(".flash", principal).forEach(annonce);
    $$(".saisons details.card[open]").forEach(chargeSaison);
    carrousel(); majEnCours(); mReprend(); lotMaj(); veille(); defileX(document); colonnes(); etapes(document); rouvre();
    essais = 0; relit();
  }

  // --- navigation sans recharger la page ---------------------------------------------------------------------------------
  // Un lien interne affiche tout de suite la page déjà vue (gardée en mémoire, avec sa position), sinon un squelette à sa
  // forme ; le contenu frais arrive ensuite et ne remplace que ce qui a changé. La barre de navigation et la recherche
  // restent en place. Au moindre doute (session expirée, nouvelle version, réponse inattendue), navigation classique.
  var page = null, gardees = [], jeton = 0, navCtrl, anticipe = null, barreHaut = principal && $(".barre-haut", principal);
  function ici() { return location.pathname + location.search; }
  function analyse(h) { return new DOMParser().parseFromString(h, "text/html"); }
  function contenuDe(html) { return $("main", analyse("<main>" + html + "</main>")); }
  function note(doc) { var m = $("#contenu", doc); if (page && m) { page.url = ici(); page.html = m.innerHTML; situe(page); } } // le bloc partiel a changé la page
  function sansBarre(m) { return Array.prototype.filter.call(m.childNodes, function (n) { return !(n.classList && n.classList.contains("barre-haut")); }); }
  function vide() {
    var f = document.createDocumentFragment();
    sansBarre(principal).forEach(function (n) { f.appendChild(n); });
    return f;
  }
  function range() { // la page quittée est gardée (8 au plus), sans la saisie abandonnée ; un squelette ne l'est pas
    if (!page) { vide(); return; }
    abandonne(principal);
    page.rangees = $$(".defile-x", principal).map(function (n) { return n.scrollLeft; });
    var f = vide();
    page.noeuds = f;
    gardees = gardees.filter(function (v) { return v.url !== page.url; }).concat(page).slice(-8);
    page = null;
  }
  function haut(y, doux) { window.scrollTo(doux ? { top: y } : { top: y, behavior: "instant" }); }
  // Le trait de l'onglet courant (son ::before) part de là où il se trouve à l'écran, même en plein mouvement.
  function marque(lien) {
    var de = $(".nav a[aria-current]"), x = de && lien && de !== lien && lien.animate && !calme() && de.getBoundingClientRect();
    var m = x && new DOMMatrix(getComputedStyle(de, "::before").transform), y = x && lien.getBoundingClientRect();
    if (x) lien.animate([{ transform: "translateX(" + (x.left + m.e - y.left) + "px) scaleX(" + x.width * m.a / y.width + ")", easing: "cubic-bezier(.32,.72,0,1)" }, { transform: "none" }], { duration: 450, pseudoElement: "::before" });
    $$(".nav a").forEach(function (a) { if (a === lien) a.setAttribute("aria-current", "page"); else a.removeAttribute("aria-current"); });
  }
  function tete(n) { if (n && barreHaut) barreHaut.replaceChild(n, barreHaut.firstElementChild); } // logo ou bouton de retour
  // Une sous-page appartient à l'onglet d'où l'on vient : c'est lui qui reste marqué, et c'est là que ramène son retour (avec
  // ses filtres). Gardé pour la session, car une action sur une fiche recharge la page. neuf : on y arrive par un lien.
  var racine;
  try { racine = JSON.parse(sessionStorage.getItem("mh-onglet")); } catch (err) {}
  if (!document.referrer && (performance.getEntriesByType("navigation")[0] || {}).type === "navigate") racine = null; // adresse tapée ou favori
  function situe(v, neuf) {
    var r = v.tete.matches(".retour-tel") && v.tete;
    if (!r && v.onglet < 0) return;
    if (!r) v.racine = [v.onglet, ici()];
    else if (neuf || !v.racine) v.racine = racine || [v.onglet, r.getAttribute("href")];
    racine = v.racine; v.onglet = racine[0];
    if (r && $$(".nav a").some(function (a) { return a.pathname === r.pathname; })) r.href = racine[1];
    try { sessionStorage.setItem("mh-onglet", JSON.stringify(racine)); } catch (err) {}
  }
  function anime(classes) { // « directe » : aucune animation ; « avance », « recule » : sous-pages ; « part », « vient » : onglets
    principal.classList.remove("directe", "avance", "recule", "part", "vient", "gauche", "droite");
    if (classes) principal.classList.add.apply(principal.classList, classes.split(" "));
  }
  function montre(v, y, classe, neuf) {
    vide(); anime(classe);
    principal.appendChild(v.noeuds); v.noeuds = null;
    page = v; document.title = v.titre;
    situe(v, neuf); marque($$(".nav a")[v.onglet]); tete(v.tete);
    var q = barreHaut && $("input", barreHaut);
    if (q && q !== document.activeElement) q.value = v.q;
    equipePage();
    if (v.rangees) $$(".defile-x", principal).forEach(function (n, i) { n.scrollLeft = v.rangees[i] || 0; }); // le navigateur l'oublie en détachant
    haut(y); v.url = ici(); termine();
  }
  function deDoc(doc) {
    var m = $("#contenu", doc), b = $(".barre-haut", m), html = m.innerHTML, f = document.createDocumentFragment(), rang = -1;
    $$(".nav a", doc).forEach(function (a, i) { if (a.hasAttribute("aria-current")) rang = i; });
    sansBarre(m).forEach(function (n) { f.appendChild(n); });
    return { html: html, noeuds: f, titre: doc.title, onglet: rang, tete: b.firstElementChild, q: $("input", b).getAttribute("value") || "", y: 0 };
  }

  // Squelettes à la forme de la page attendue, avec les classes des vraies pages : rien ne bouge quand le contenu arrive.
  function rep(n, h) { return new Array(n + 1).join(h); }
  function squelettePage(url) {
    var L = '<span class="squelette squelette-ligne"></span>', C = '<span class="squelette squelette-ligne squelette-court"></span>', B = '<span class="squelette squelette-bouton"></span>';
    var affiche = '<li class="affiche"><span class="affiche-lien"><span class="affiche-image squelette"></span>' + L + C + '</span></li>';
    var ligne = '<div class="reglage"><span class="squelette squelette-puce"></span>' + L + '</div>', h;
    var chemin = url.split("?")[0];
    if (chemin === "/") h = '<div class="squelette squelette-heros"></div>' + rep(3, '<section class="rangee">' + C + '<ul>' + rep(8, affiche) + '</ul></section>');
    else if (chemin === "/bibliotheque") h = '<div class="ligne-serree">' + rep(3, B) + '</div><ul class="affiches">' + rep(24, affiche) + '</ul>';
    else if (chemin === "/calendrier") h = C + rep(6, '<section class="agenda-jour"><span class="squelette squelette-puce"></span><ul class="agenda-liste"><li class="ligne-squelette"><span class="agenda-image squelette"></span>' + L + '</li></ul></section>');
    else if (chemin === "/activite") h = '<div class="card"><div class="squelette squelette-bloc"></div></div><div class="ligne-serree">' + rep(3, B) + '</div><div class="card">' + rep(7, '<div class="ligne-squelette"><span class="squelette vignette vignette-carree"></span>' + L + '</div>') + '</div>';
    else if (/^\/media\/\d+$/.test(chemin)) h = '<div class="fiche avec-fond"><span class="fiche-affiche squelette"></span><div class="fiche-corps"><div class="squelette squelette-heros"></div><div class="ligne-serree">' + rep(3, B) + '</div>' + rep(3, L) + C + '<div class="card reglages">' + rep(4, ligne) + '</div></div></div>';
    else h = C + rep(chemin === "/reglages" ? 3 : 2, '<section class="section-reglages">' + C + '<div class="card reglages">' + rep(5, ligne) + '</div></section>');
    var d = document.createElement("div");
    d.className = "squelette-page"; d.setAttribute("role", "status"); d.setAttribute("aria-label", "Chargement en cours");
    d.innerHTML = h;
    return d;
  }

  function demande(url, signal) {
    return fetch(url, { signal: signal, credentials: "same-origin" }).then(function (r) {
      return (/text\/html/.test(r.headers.get("Content-Type")) ? r.text() : Promise.resolve("")).then(function (h) {
        var doc = analyse(h), u = new URL(r.url);
        // introuvable (404) garde l'habillage ; tout le reste d'inattendu repasse par le navigateur
        var classique = !$("#contenu > .barre-haut", doc) || u.pathname === "/login" || doc.documentElement.getAttribute("data-build") !== construit;
        return { doc: doc, url: u.pathname + u.search, classique: classique };
      });
    });
  }
  // va affiche une page. sens : "avance" (vers une sous-page), "recule" (retour), "" (onglet) ou "directe" (historique).
  // Changement d'onglet : la page en place s'efface là où elle est, puis la nouvelle, déjà construite, glisse du côté de son
  // onglet. Une seule page à l'écran à la fois et rien d'autre à calculer pendant le mouvement : c'est ce qui le rend fluide.
  function va(url, o) {
    var moi = ++jeton, debut = Date.now(), recu = null, liens = $$(".nav a");
    var pas = o.lien ? liens.indexOf(o.lien) - liens.indexOf($(".nav a[aria-current]")) : 0;
    var cote = pas && !calme() ? (pas > 0 ? " droite" : " gauche") : "";
    if (navCtrl) navCtrl.abort();
    navCtrl = new AbortController();
    if (pCtrl) pCtrl.abort();
    if (rCtrl) rCtrl.abort();
    $$("[aria-busy]", principal).forEach(function (b) { b.removeAttribute("aria-busy"); });
    $$("dialog[open]").forEach(function (d) { d.close(); });
    $$(".suggestions").forEach(function (b) { b.hidden = true; });
    clearTimeout(timer); if (ctrl) ctrl.abort(); // suggestions en route
    if (document.activeElement) document.activeElement.blur(); // le clavier du téléphone se referme
    var v = gardees.filter(function (g) { return g.url === url; })[0], p;
    if (!v) {
      p = anticipe && anticipe.url === url && Date.now() - anticipe.t < 5000 ? anticipe.p : demande(url, navCtrl.signal);
      p.then(function (r) { recu = r; }, function () {});
    }
    anticipe = null;
    if (o.lien) marque(o.lien);
    if (cote) { anime("part" + cote); setTimeout(suite, 120); } else suite();

    function repos(f) { // une fois la nouvelle page posée
      setTimeout(function () { if (moi === jeton) { anime("directe"); f(); } }, 480);
    }
    function suite() {
      if (moi !== jeton) return;
      if (page) page.y = window.scrollY;
      range();
      if (o.pousse) { history.scrollRestoration = "manual"; history.pushState({ n: ++rang }, "", url); }
      if (v) {
        gardees = gardees.filter(function (g) { return g !== v; });
        montre(v, o.sens === "avance" && o.pousse ? 0 : v.y, cote ? "vient" + cote : o.sens || "directe", o.pousse);
        if (cote || o.sens) repos(actualise); else actualise();
        return;
      }
      var attente = !recu, pose = Date.now();
      if (attente) {
        anime(cote ? "vient" + cote : o.sens || "directe");
        principal.appendChild(squelettePage(url));
        if (o.lien) {
          var logo = document.createElement("span"); logo.className = "marque-mobile"; logo.appendChild($(".nav .logo").cloneNode());
          tete(logo);
        }
        haut(0);
      }
      p.then(function (r) { // le squelette finit son entrée avant de laisser la place
        return attente && cote ? new Promise(function (ok) { setTimeout(ok, Math.max(0, 480 - (Date.now() - pose)), r); }) : r;
      }).then(function (r) {
        if (moi !== jeton) return;
        if (r.classique) { location.replace(url); return; }
        if (r.url !== url) history.replaceState(history.state, "", r.url);
        if (cote && !attente) { montre(deDoc(r.doc), 0, "vient" + cote); repos(function () {}); }
        else montre(deDoc(r.doc), 0, !cote && Date.now() - debut < 150 && o.sens !== "directe" ? o.sens : ""); // squelette déjà vu : simple fondu
        if (o.clavier) { principal.tabIndex = -1; principal.focus({ preventScroll: true }); }
      }).catch(function (err) {
        if (moi !== jeton || err.name === "AbortError") return;
        vide();
        principal.insertAdjacentHTML("beforeend", '<div class="card vide"><p>Connexion impossible. Vérifie le réseau puis réessaie.</p><button type="button" data-recommence>Réessayer</button></div>');
      });
    }
  }

  // Page déjà à l'écran : on compare l'ancien et le nouveau HTML du serveur et on ne touche que ce qui diffère. Rien ne bouge
  // pendant une saisie, une sélection, un menu ouvert ou une fenêtre ouverte.
  function corrige(a, n, v) {
    if (a.isEqualNode(n)) return;
    var memes = a.nodeType === 1 && a.nodeName === n.nodeName && a.nodeName === v.nodeName && a.childNodes.length === n.childNodes.length && a.childNodes.length === v.childNodes.length;
    if (!memes) { v.replaceWith(n); return; }
    Array.prototype.forEach.call(n.attributes, function (t) { if (a.getAttribute(t.name) !== t.value) v.setAttribute(t.name, t.value); });
    Array.prototype.forEach.call(a.attributes, function (t) { if (!n.hasAttribute(t.name)) v.removeAttribute(t.name); });
    var ea = Array.prototype.slice.call(a.childNodes), en = Array.prototype.slice.call(n.childNodes), ev = Array.prototype.slice.call(v.childNodes);
    ea.forEach(function (x, i) { corrige(x, en[i], ev[i]); });
  }
  function enUsage() {
    var a = document.activeElement;
    return $("dialog[open], details.menu-tri[open], [aria-busy=true]") || $("input[name=id]:checked", principal) ||
      (a && a !== principal && principal.contains(a) && a.matches("input, select, textarea"));
  }
  function actualise() { // promesse tenue quand la page est à jour, ou si elle n'a pas pu l'être
    var moi = jeton, url = ici(), v = page;
    if (!v) return Promise.resolve();
    var long = $("#lot [name=retour]"); // longue liste : relue sur toute sa longueur affichée
    return demande(long ? long.value : url, navCtrl && navCtrl.signal).then(function (r) {
      if (moi !== jeton || v !== page || url !== ici() || enUsage()) return;
      if (r.classique) { location.reload(); return; }
      relitSaisons();
      var neuf = $("#contenu", r.doc), html = neuf.innerHTML;
      if (html === v.html) return;
      var a = sansBarre(contenuDe(v.html)), n = sansBarre(neuf), l = sansBarre(principal);
      if (a.length !== n.length || a.length !== l.length) { var d = deDoc(r.doc); d.racine = v.racine; montre(d, window.scrollY, "directe"); return; }
      a.forEach(function (x, i) { corrige(x, n[i], l[i]); });
      v.html = html; v.titre = document.title = r.doc.title;
      equipePage();
    }).catch(function (err) { if (moi === jeton && err.name !== "AbortError") toast("Actualisation impossible. Vérifie la connexion.", true); });
  }

  if (principal && barreHaut) {
    equipePage();
    page = { url: ici(), html: htmlServi, titre: document.title, onglet: $$(".nav a").indexOf($(".nav a[aria-current]")), tete: barreHaut.firstElementChild, q: $("input", barreHaut).getAttribute("value") || "", y: 0 };
    situe(page); marque($$(".nav a")[page.onglet]);
    // rend le défilement au navigateur si la page est vraiment quittée ou rechargée
    window.addEventListener("pagehide", function () { history.scrollRestoration = "auto"; });
    var interne = function (e) { // le lien à suivre ici, ou rien
      var a = e.target.closest && e.target.closest("a[href]");
      if (!a || a.origin !== location.origin || a.target || a.hash || a.hasAttribute("download") || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey || e.button !== 0) return null;
      return a.matches("[data-fenetre], [data-recherche], [data-reessaie]") ? null : a;
    };
    // Dès l'appui sur un onglet, la page est demandée : une centaine de millisecondes gagnées avant le relâchement.
    document.addEventListener("pointerdown", function (e) {
      var a = interne(e), url = a && a.pathname + a.search;
      if (!a || !a.closest(".nav") || url === ici() || gardees.some(function (g) { return g.url === url; })) return;
      anticipe = { url: url, t: Date.now(), p: demande(url) };
      anticipe.p.catch(function () {});
    }, { passive: true });
    document.addEventListener("click", function (e) {
      var a = !e.defaultPrevented && interne(e);
      if (a) {
        var url = a.pathname + a.search, nav = a.closest(".nav");
        e.preventDefault();
        if (url === ici() && (nav || page)) { haut(0, true); if (!nav) actualise(); return; } // retoucher l'onglet courant remonte en haut
        va(url, { pousse: url !== ici(), lien: nav && a, sens: nav ? "" : a.matches(".retour-tel") ? "recule" : "avance", clavier: e.detail === 0 });
      } else if (!e.defaultPrevented && e.target.closest && e.target.closest("[data-recommence]")) va(ici(), { sens: "" });
    });
    document.addEventListener("submit", function (e) { // recherche et filtres (GET)
      var f = e.target;
      if (e.defaultPrevented || (f.getAttribute("method") || "get").toLowerCase() !== "get") return;
      var u = new URL(f.getAttribute("action") || location.pathname, location.href);
      if (u.origin !== location.origin) return;
      e.preventDefault();
      u.search = new URLSearchParams(new FormData(f)).toString();
      va(u.pathname + u.search, { pousse: true, sens: "avance" });
    });
    window.addEventListener("popstate", function (e) {
      var url = ici(), n = (e.state || {}).n || 0, recule = n < rang;
      rang = n;
      if (page && page.url === url) return; // simple ancre
      if (page && page.url.split("?")[0] === location.pathname && $("[data-partiel]")) { partiel(url, false); return; }
      va(url, { sens: e.hasUAVisualTransition === false ? recule ? "recule" : "avance" : "directe" }); // le navigateur a pu montrer son propre glissement
    });
  } else equipePage(); // page de connexion
})();

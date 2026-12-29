// Appliqué avant l'affichage : évite le flash de thème. Mémorisé dans localStorage ("clair" | "sombre").
try { var t = localStorage.getItem("mh-theme"); if (t) {
  document.documentElement.setAttribute("data-theme", t);
  // le fond du navigateur suit aussi, avant même la feuille de style : sinon un éclair blanc
  document.querySelector("meta[name=color-scheme]").content = t === "sombre" ? "dark" : "light";
} } catch (e) {}
// Mode économie de données : pas d'affiches sur réseau lent ou si le navigateur le demande.
try { var c = navigator.connection; if (c && (c.saveData || /(^|-)2g$/.test(c.effectiveType || ""))) document.documentElement.classList.add("eco"); } catch (e) {}
// Contour de focus : seulement quand on navigue au clavier. Au doigt ou à la souris, le navigateur en laissait un sur l'élément
// qui avait ouvert une fenêtre.
addEventListener("keydown", function (e) { if (e.key === "Tab") document.documentElement.classList.add("clavier"); }, true);
addEventListener("pointerdown", function () { document.documentElement.classList.remove("clavier"); }, true);
// Arrivée depuis l'écran de lancement : l'adresse redevient celle de l'accueil.
if (location.search === "?lancement") {
  history.replaceState(null, "", "/");
  var racine = document.documentElement.classList, lance = false;
  racine.add("arrivee");
  // le mouvement attend l'accueil chargé, puis quatre images de suite sans retard : lancé pendant le travail de la page, il
  // saccaderait. Au bout de 1,2 s il part quand même.
  var part = function () {
    if (lance) return;
    lance = true;
    var calme = 0, avant = 0, fin = performance.now() + 500;
    requestAnimationFrame(function image(t) {
      calme = avant && t - avant < 34 ? calme + 1 : 0;
      avant = t;
      if (calme < 4 && t < fin) requestAnimationFrame(image); else racine.add("part");
    });
  };
  addEventListener("load", part);
  setTimeout(part, 700);
  addEventListener("animationend", function (e) { if (e.animationName === "eloigne") racine.remove("arrivee", "part"); });
}

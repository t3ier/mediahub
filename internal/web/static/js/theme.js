// Appliqué avant l'affichage : évite le flash de thème. Mémorisé dans localStorage ("clair" | "sombre").
try { var t = localStorage.getItem("mh-theme"); if (t) document.documentElement.setAttribute("data-theme", t); } catch (e) {}
// Mode économie de données : pas d'affiches sur réseau lent ou si le navigateur le demande.
try { var c = navigator.connection; if (c && (c.saveData || /(^|-)2g$/.test(c.effectiveType || ""))) document.documentElement.classList.add("eco"); } catch (e) {}

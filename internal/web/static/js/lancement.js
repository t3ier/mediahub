// Écran de lancement : le logo reste affiché jusqu'à ce que le serveur ait répondu. La demande part une fois le logo peint
// (deux images) ; le délai sert de secours si la page n'est pas encore visible.
var parti = false;
function suite() { if (!parti) { parti = true; location.replace("/?lancement"); } }
requestAnimationFrame(function () { requestAnimationFrame(suite); });
setTimeout(suite, 300);

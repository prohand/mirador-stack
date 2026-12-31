// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/42-waiting-bar.js : fine barre en haut de l'écran quand la page suivante tarde.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Barre d'attente (SPEC § 574) : après un clic, rien ne bougeait tant que le
// serveur n'avait pas répondu, surtout dans l'application installée, sans la
// barre du navigateur. Visible après 0,2 s seulement : une page rapide ne
// montre rien. Elle ne mesure rien, elle dit « c'est parti ».
var attentePage = (function () {
  var barre = null, debut = 0, fin = 0;
  function arreter() {
    clearTimeout(debut);
    clearTimeout(fin);
    if (barre) { barre.remove(); barre = null; }
  }
  function partir() {
    arreter();
    debut = setTimeout(function () {
      barre = document.createElement("div");
      barre.className = "barre-attente";
      barre.setAttribute("aria-hidden", "true");
      document.body.appendChild(barre);
    }, 200);
    // Fichier téléchargé, départ annulé : pas de page suivante.
    fin = setTimeout(arreter, 15000);
  }
  // Ces adresses donnent un fichier : la page reste.
  var FICHIER = /\.(csv|json|ya?ml|svg|png|pdf|zip|gz|tar|db|msi|sh|ps1)$|\/(export|download)(\/|$)/i;
  document.addEventListener("click", function (e) {
    var a = e.button === 0 && !e.ctrlKey && !e.metaKey && !e.shiftKey && !e.altKey && e.target.closest && e.target.closest("a[href]");
    if (!a || typeof a.href !== "string" || a.hasAttribute("download") || (a.target && a.target !== "_self")) { return; }
    var u = new URL(a.href, location.href);
    if (u.origin !== location.origin || FICHIER.test(u.pathname) || (u.hash && u.pathname + u.search === location.pathname + location.search)) { return; }
    // Un peu plus tard : un autre script a pu ouvrir le lien dans la page.
    setTimeout(function () { if (!e.defaultPrevented) { partir(); } }, 0);
  });
  document.addEventListener("submit", function (e) {
    var f = e.target, b = e.submitter;
    if (!f || !f.getAttribute) { return; }
    var cible = (b && b.getAttribute("formtarget")) || f.getAttribute("target") || "";
    var vers = (b && b.getAttribute("formaction")) || f.getAttribute("action") || "";
    if ((cible && cible !== "_self") || FICHIER.test(vers.split("?")[0])) { return; }
    setTimeout(function () { if (!e.defaultPrevented) { partir(); } }, 0);
  });
  // Retour arrière (page gardée en mémoire par le navigateur).
  window.addEventListener("pageshow", arreter);
  return { partir: partir, arreter: arreter };
})();

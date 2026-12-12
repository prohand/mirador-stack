// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/28-double-envoi.js : double envoi évité (doit rester la dernière partie).
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/LISEZMOI.md). Mode strict donné par 01-base.js.

// Double envoi évité (SPEC § 182, revue de l'interface du 10/12) : au
// départ d'un formulaire POST, le bouton cliqué (lui seul) est désactivé le
// temps que la page suivante arrive. Écouté sur le document, après les
// autres scripts : un envoi arrêté (confirmation refusée, boîte du code
// 2FA, envoi par fetch) ne bloque rien ; le code saisi, le formulaire
// repart (requestSubmit) et le bouton est alors désactivé.
(function () {
  function reactiver(b) {
    if (!b.hasAttribute("data-envoi")) { return; }
    b.disabled = false;
    b.removeAttribute("data-envoi");
  }
  document.addEventListener("submit", function (e) {
    var f = e.target, b = e.submitter;
    if (e.defaultPrevented || !f || !b || !f.getAttribute) { return; }
    var methode = (b.getAttribute("formmethod") || f.getAttribute("method") || "get").toLowerCase();
    var cible = b.getAttribute("formtarget") || f.getAttribute("target") || "";
    if (methode !== "post" || (cible && cible !== "_self")) { return; }
    // Un peu plus tard : les données du formulaire sont déjà prises (un
    // bouton désactivé tout de suite ne serait pas envoyé avec son nom).
    window.setTimeout(function () {
      if (e.defaultPrevented) { return; } // arrêté par un script écouté après celui-ci
      b.disabled = true;
      b.setAttribute("data-envoi", "");
      // Pas de nouvelle page (fichier téléchargé, serveur lent) : bouton
      // rendu après 10 s.
      window.setTimeout(function () { reactiver(b); }, 10000);
    }, 0);
  });
  // Retour arrière (page gardée en mémoire par le navigateur) : boutons rendus.
  window.addEventListener("pageshow", function () {
    document.querySelectorAll("[data-envoi]").forEach(reactiver);
  });
})();

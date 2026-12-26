// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/20-phone-top-bar.js : téléphone : barre du haut « à la iOS ».
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Téléphone : barre du haut « à la iOS » (SPEC § 86). html.defile dès que la
// page a défilé (verre dépoli) ; html.titre-cache quand le grand titre (h1)
// est passé sous la barre : son texte apparaît alors centré dans la barre.
(function () {
  var barre = document.querySelector(".barre");
  if (!barre) { return; }
  var titre = document.createElement("div");
  titre.className = "titre-ios";
  titre.setAttribute("aria-hidden", "true");
  barre.appendChild(titre);
  var racine = document.documentElement, h1 = null, obs = null, passe = false;
  // Jamais en haut de la page : « Ouvrir admin » y occupe la même place
  // (SPEC § 407).
  function montrer() {
    var y = window.scrollY;
    racine.classList.toggle("titre-cache", y > 4 && (obs ? passe : y > 40));
  }
  // Texte du titre sans ses pastilles (« pve1 », pas « pve1 En ligne 3 à
  // valider… » : retour du 20/11).
  function texteTitre(el) {
    var copie = el.cloneNode(true);
    copie.querySelectorAll(".pastille, small, .badge, [hidden]").forEach(function (x) { x.remove(); });
    var t = copie.textContent.replace(/\s+/g, " ").trim();
    return t || el.textContent.trim();
  }
  function suivreTitre() {
    var nouveau = document.querySelector(".contenu h1");
    if (nouveau === h1) { return; }
    h1 = nouveau;
    titre.textContent = h1 ? texteTitre(h1) : document.title.replace(/ — mirador$/, "");
    if (obs) { obs.disconnect(); obs = null; }
    passe = false;
    if (h1 && window.IntersectionObserver) {
      // Le titre est « caché » quand il passe sous la barre (hauteur de la barre).
      // Descendre puis remonter vite : deux nouvelles d'un coup, la dernière compte.
      obs = new IntersectionObserver(function (e) { passe = !e[e.length - 1].isIntersecting; montrer(); },
        { rootMargin: "-" + Math.round(barre.getBoundingClientRect().height) + "px 0px 0px 0px" });
      obs.observe(h1);
    }
    montrer();
  }
  function defile() {
    racine.classList.toggle("defile", window.scrollY > 4);
    montrer();
  }
  suivreTitre();
  defile();
  window.addEventListener("scroll", defile, { passive: true });
  document.addEventListener("mirador:fragment", suivreTitre);
})();


// Téléphone : boutons d'en-tête de page rangés (SPEC § 249.3). Dans
// « .titre-page > .actions », le premier bouton reste visible ; les autres
// (sauf la navigation ‹ ›) passent derrière un bouton « ⋯ ». Rien ne
// bouge dans la page : le CSS cache ou montre (ordinateur : « ⋯ » caché).
(function () {
  function ranger() {
    document.querySelectorAll(".titre-page:not(.fiche-sonde) > .actions:not([data-plus-actions]), .logs-tete > .actions:not([data-plus-actions])").forEach(function (a) {
      var autres = Array.prototype.filter.call(a.children, function (x) { return !x.matches("nav, .voisines"); });
      if (autres.length < 2) { return; }
      a.setAttribute("data-plus-actions", "");
      var b = document.createElement("button");
      b.type = "button";
      b.className = "secondaire plus-actions";
      b.textContent = "⋯";
      b.setAttribute("aria-label", T("Plus d'actions"));
      b.setAttribute("aria-expanded", "false");
      b.addEventListener("click", function () {
        var ouvert = a.classList.toggle("deplie");
        b.setAttribute("aria-expanded", ouvert ? "true" : "false");
      });
      autres[0].insertAdjacentElement("afterend", b);
    });
  }
  ranger();
  document.addEventListener("mirador:fragment", ranger);
})();

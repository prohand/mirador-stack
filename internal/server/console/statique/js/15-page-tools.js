// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/15-page-tools.js : copier, barre « Enregistrer », blocs repliables retenus, onglets-filtres, panneau de détail, vues retenues.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Bouton « Copier » (SPEC § 36) : [data-copier="#id"] copie le texte de
// l'élément visé (commande d'installation, token d'un équipement).
(function () {
  document.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-copier]");
    if (!b) { return; }
    var cible = document.querySelector(b.getAttribute("data-copier"));
    if (!cible || !navigator.clipboard || !navigator.clipboard.writeText) { return; }
    e.preventDefault();
    navigator.clipboard.writeText(cible.textContent.trim()).then(function () {
      copieFaite(b);
    }, function () {});
  });
})();

// Barre « Enregistrer » collée en bas (SPEC § 38) : dit s'il y a des
// changements pas encore enregistrés dans le formulaire. Quitter la page
// avec des changements non envoyés demande confirmation au navigateur
// (SPEC § 182, revue de l'interface du 10/12) ; plus rien après l'envoi.
(function () {
  var formes = [], ecoute = false;
  function avertir(e) {
    var reste = formes.some(function (f) { return f.modifie && !f.envoye; });
    if (reste) { e.preventDefault(); e.returnValue = ""; }
  }
  document.querySelectorAll("form[data-barre-enregistrer]").forEach(function (f) {
    var barre = f.querySelector(".barre-enregistrer"), etat = f.querySelector("[data-barre-etat]");
    if (!barre || !etat) { return; }
    var n = {};
    function noter(e) {
      var c = e.target;
      if (!c.name || c.name === "code" || c.name === "csrf") { return; }
      n[c.name] = true;
      var k = Object.keys(n).length;
      barre.classList.add("modifie");
      etat.textContent = k === 1 ? T("1 changement non enregistré") : mettre(T("%d changements non enregistrés"), k);
      f.modifie = true;
      f.envoye = false;
      // Posé au premier changement seulement : sinon le navigateur ne
      // garderait plus la page en mémoire pour le retour arrière.
      if (!ecoute) { ecoute = true; window.addEventListener("beforeunload", avertir); }
    }
    formes.push(f);
    f.addEventListener("input", noter);
    f.addEventListener("change", noter);
  });
  // Envoi du formulaire : plus d'avertissement. Écouté sur le document,
  // après la demande du code 2FA : un envoi arrêté par la boîte du code
  // (e.defaultPrevented) ne compte pas.
  document.addEventListener("submit", function (e) {
    if (!e.defaultPrevented && formes.indexOf(e.target) >= 0) { e.target.envoye = true; }
  });
})();

// Blocs repliables retenus (SPEC § 42) : <details data-memoire-ouvert="nom">.
// data-ouvrir : ouvert d'office (problème : service en échec, mises à jour
// de sécurité en attente) ; sinon l'état choisi est retenu par ce navigateur.
(function () {
  "use strict";
  // recharge : le bloc a déjà repris l'état d'avant, on ne l'ouvre pas.
  function suivre(d, recharge) {
    if (d.suivi) { return; }
    d.suivi = true;
    var cle = "mirador.ouvert." + d.getAttribute("data-memoire-ouvert");
    var ouvert = false;
    try { ouvert = window.localStorage.getItem(cle) === "1"; } catch (e) { /* navigateur sans stockage */ }
    if (!recharge && (d.hasAttribute("data-ouvrir") || ouvert)) { d.open = true; }
    // L'écoute commence après l'ouverture d'office : seul un clic est retenu.
    window.setTimeout(function () {
      d.addEventListener("toggle", function () {
        try { window.localStorage.setItem(cle, d.open ? "1" : "0"); } catch (e) { /* rien */ }
      });
    }, 0);
  }
  function tout(recharge) { document.querySelectorAll("details[data-memoire-ouvert]").forEach(function (d) { suivre(d, recharge); }); }
  tout(false);
  document.addEventListener("mirador:fragment", function () { tout(true); }); // bloc rechargé (SPEC § 527)
})();

// Blocs ouverts d'office, repliables (SPEC § 421) : <details open
// data-memoire-ferme="nom">. Ce navigateur retient ceux qui ont été repliés
// (200 au plus).
(function () {
  "use strict";
  var cle = "mirador.fermes";
  function lire() {
    try { var l = JSON.parse(window.localStorage.getItem(cle)); return Array.isArray(l) ? l : []; } catch (e) { return []; }
  }
  function tout() {
    var fermes = lire();
    document.querySelectorAll("details[data-memoire-ferme]").forEach(function (d) {
      if (d.suivi) { return; }
      d.suivi = true;
      var nom = d.getAttribute("data-memoire-ferme");
      if (fermes.indexOf(nom) >= 0) { d.open = false; }
      window.setTimeout(function () {
        d.addEventListener("toggle", function () {
          var l = lire().filter(function (x) { return x !== nom; });
          if (!d.open) { l.push(nom); }
          try { window.localStorage.setItem(cle, JSON.stringify(l.slice(-200))); } catch (e) { /* stockage refusé */ }
        });
      }, 0);
    });
  }
  tout();
  document.addEventListener("mirador:fragment", tout); // liste rechargée (SPEC § 524)
})();

// Onglets qui filtrent les lignes d'un tableau (SPEC § 42.2) :
// <p data-onglets-lignes="nom"><button data-filtre="echec">…</button></p> et
// <table data-lignes-filtrees="nom"> dont les lignes ont data-groupes="echec …".
// Le filtre « Filtrer ce tableau » reste indépendant (attribut à part).
(function () {
  "use strict";
  var choix = {}; // filtre de chaque tableau : repris si le bloc est rechargé (SPEC § 529)
  function appliquer(barre) {
    var nom = barre.getAttribute("data-onglets-lignes"), f = choix[nom] || "";
    var table = document.querySelector('table[data-lignes-filtrees="' + nom + '"]');
    if (!table) { return; }
    barre.querySelectorAll("button[data-filtre]").forEach(function (x) {
      var actif = x.getAttribute("data-filtre") === f;
      x.classList.toggle("actif", actif);
      x.setAttribute("aria-pressed", actif ? "true" : "false");
    });
    Array.prototype.forEach.call(table.tBodies[0].rows, function (l) {
      var g = " " + (l.getAttribute("data-groupes") || "") + " ";
      if (f === "" || g.indexOf(" " + f + " ") >= 0) { l.removeAttribute("data-onglet-cache"); }
      else { l.setAttribute("data-onglet-cache", ""); }
    });
  }
  document.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-onglets-lignes] button[data-filtre]");
    if (!b) { return; }
    var barre = b.closest("[data-onglets-lignes]");
    choix[barre.getAttribute("data-onglets-lignes")] = b.getAttribute("data-filtre");
    appliquer(barre);
  });
  document.addEventListener("mirador:fragment", function () {
    document.querySelectorAll("[data-onglets-lignes]").forEach(function (barre) {
      if (choix[barre.getAttribute("data-onglets-lignes")]) { appliquer(barre); }
    });
  });
})();

// Panneau de détail au clic (SPEC § 42.4) : a[data-panneau] charge un
// fragment du serveur dans un panneau à droite (au-dessus d'un voile).
// Fermeture : bouton, Échap, clic sur le voile ; le focus revient au lien.
// Sans JavaScript, le lien ouvre une page complète.
(function () {
  "use strict";
  var voile = null, panneau = null, origine = null;
  function creer() {
    if (panneau) { return; }
    voile = document.createElement("div");
    voile.className = "voile-panneau";
    voile.hidden = true;
    panneau = document.createElement("aside");
    panneau.className = "panneau-detail";
    panneau.setAttribute("role", "dialog");
    panneau.setAttribute("aria-modal", "true");
    panneau.setAttribute("aria-label", T("Détail"));
    panneau.hidden = true;
    panneau.tabIndex = -1;
    document.body.appendChild(voile);
    document.body.appendChild(panneau);
    voile.addEventListener("click", fermer);
  }
  function fermer() {
    if (!panneau || panneau.hidden) { return; }
    panneau.hidden = true;
    voile.hidden = true;
    document.body.classList.remove("panneau-ouvert");
    if (origine && origine.focus) { origine.focus(); }
  }
  function ouvrir(lien) {
    creer();
    if (panneau.hidden) { origine = lien; }
    panneau.setAttribute("aria-busy", "true");
    fetch(lien.getAttribute("href"), { headers: { "X-Requested-With": "mirador" }, credentials: "same-origin" })
      .then(function (r) { if (!r.ok) { throw new Error(String(r.status)); } return r.text(); })
      .then(function (html) {
        panneau.innerHTML = html; // fragment du serveur (gabarit échappé)
        panneau.hidden = false;
        voile.hidden = false;
        document.body.classList.add("panneau-ouvert");
        panneau.removeAttribute("aria-busy");
        var f = panneau.querySelector("[data-fermer-panneau]");
        (f || panneau).focus();
      })
      .catch(function () { window.location.href = lien.getAttribute("href"); });
  }
  document.addEventListener("click", function (e) {
    var a = e.target.closest && e.target.closest("a[data-panneau]");
    if (a && !e.ctrlKey && !e.metaKey && !e.shiftKey && e.button === 0) { e.preventDefault(); ouvrir(a); return; }
    if (e.target.closest && e.target.closest("[data-fermer-panneau]")) {
      if (panneau && panneau.contains(e.target)) { fermer(); }
      else { window.history.back(); }
    }
  });
  document.addEventListener("keydown", function (e) { if (e.key === "Escape") { fermer(); } });
})();

// Vues retenues par le compte (SPEC § 182, revue de l'interface du 10/12) :
// période des fiches machine et des tableaux, onglet Résumé / Ruche, vue
// des conteneurs. Le serveur les retient quand l'adresse en donne une et
// les applique tout de suite sinon (avant : ce navigateur les gardait et
// rechargeait la page, construite deux fois). Ici, seulement la reprise des
// anciens choix de ce navigateur : envoyés une fois au compte (sans
// remplacer un choix déjà fait ailleurs), puis effacés. Pas de rechargement.
(function () {
  var anciens = { periode: "mirador-periode", accueil: "mirador-vue-accueil", conteneurs: "mirador.conteneurs.vue" };
  var csrf = document.body.getAttribute("data-csrf"), corps = new URLSearchParams(), cles = [];
  if (!csrf) { return; }
  try {
    Object.keys(anciens).forEach(function (k) {
      var v = window.localStorage.getItem(anciens[k]);
      if (v !== null) { corps.set(k, v); cles.push(anciens[k]); }
    });
  } catch (e) { return; /* stockage refusé : rien à reprendre */ }
  if (!cles.length) { return; }
  fetch("/account/views", { method: "POST", body: corps, credentials: "same-origin",
    headers: { "X-CSRF": csrf, "X-Requested-With": "mirador" } })
    .then(function (r) {
      if (!r.ok) { return; } // réessayé à la page suivante
      cles.forEach(function (c) { try { window.localStorage.removeItem(c); } catch (e) { /* rien */ } });
    })
    .catch(function () { /* hors ligne : réessayé plus tard */ });
})();


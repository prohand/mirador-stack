// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/07-keyboard-2fa-code.js : raccourcis clavier, champ du code 2FA des actions sensibles.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Raccourcis clavier (SPEC § 182, revue de l'interface, A9) :
//   « ⌘ K » affiché sur Mac (Ctrl+K y marche aussi) ;
//   « / » : aller au premier champ de filtre visible de la page ;
//   « ? » : liste des raccourcis ;
//   « g » puis « v », « m », « a », « l » : Vue d'ensemble, Machines,
//   Alertes, Logs (SPEC § 227.8 ; seulement si la page est au menu) ;
//   « j » / « k » : machine suivante / précédente sur sa fiche (§ 227.7).
// Jamais pendant une saisie (champ, liste, zone de texte) ni avec Ctrl, Alt
// ou ⌘, pour ne pas gêner la frappe ni les raccourcis du navigateur.
(function () {
  var mac = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent || "");
  if (mac) {
    document.querySelectorAll("[data-aller] kbd").forEach(function (k) { k.textContent = "⌘ K"; });
    document.querySelectorAll("[data-aller]").forEach(function (b) {
      if (b.title) { b.title = b.title.replace("Ctrl+K", "⌘K"); }
    });
  }
  function enSaisie(e) {
    var c = e.target;
    return c && (c.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(c.tagName));
  }
  function champFiltre() {
    var liste = document.querySelectorAll('main input[type="search"], main input.filtre-tableau, main input[data-filtre-parc], main input[data-filtre-alertes]');
    for (var i = 0; i < liste.length; i++) {
      if (liste[i].offsetParent !== null && !liste[i].disabled) { return liste[i]; }
    }
    return null;
  }
  var attenteG = 0, ALLER = { v: "/", m: "/machines", a: "/alerts", l: "/logs" };
  var boite = null;
  function aide() {
    if (!boite) {
      boite = document.createElement("dialog");
      boite.className = "code-boite raccourcis-boite";
      var h = document.createElement("h2");
      h.textContent = T("Raccourcis clavier");
      boite.appendChild(h);
      var dl = document.createElement("dl");
      [[mac ? "⌘ K" : "Ctrl K", T("Aller à une machine, un tableau ou une page")],
       ["/", T("Aller au champ de filtre de la page")],
       ["?", T("Afficher cette liste")],
       ["g v", T("Aller à la vue d'ensemble")],
       ["g m", T("Aller aux machines")],
       ["g a", T("Aller aux alertes")],
       ["g l", T("Aller aux logs")],
       ["j / k", T("Machine suivante / précédente (sur sa fiche)")],
       [T("Échap"), T("Fermer une boîte ou un panneau")]].forEach(function (r) {
        var dt = document.createElement("dt"), k = document.createElement("kbd"), dd = document.createElement("dd");
        k.textContent = r[0]; dt.appendChild(k); dd.textContent = r[1];
        dl.appendChild(dt); dl.appendChild(dd);
      });
      boite.appendChild(dl);
      var f = document.createElement("form");
      f.method = "dialog"; f.className = "ligne";
      var b = document.createElement("button");
      b.textContent = T("Fermer");
      f.appendChild(b); boite.appendChild(f);
      document.body.appendChild(boite);
    }
    if (!boite.open) { boite.showModal(); }
  }
  document.addEventListener("keydown", function (e) {
    if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey || enSaisie(e)) { return; }
    if (document.querySelector("dialog[open]")) { return; }
    if (e.key === "/") {
      var c = champFiltre();
      if (c) { e.preventDefault(); c.focus(); c.select(); }
    } else if (e.key === "?") {
      e.preventDefault();
      aide();
    } else if (attenteG && Date.now() - attenteG < 1500 && ALLER[e.key]) {
      // « g » puis une lettre : la page n'est ouverte que si elle est au
      // menu (droits du compte, module activé).
      attenteG = 0;
      var lien = document.querySelector('.barre nav a[href="' + ALLER[e.key] + '"]');
      if (lien) { e.preventDefault(); window.location.href = lien.href; }
    } else if (e.key === "g") {
      attenteG = Date.now();
    } else if (e.key === "j" || e.key === "k") {
      var v = document.querySelector('main .voisines a[rel="' + (e.key === "j" ? "next" : "prev") + '"]');
      if (v) { e.preventDefault(); window.location.href = v.href; }
    }
  });
})();

// Code 2FA des actions sensibles : comme sur la page de connexion, un champ
// caché « nom d'utilisateur » rattache le formulaire au bon compte, pour que
// Vaultwarden / Bitwarden propose d'y remplir le code TOTP. Champ SANS nom :
// il n'est jamais envoyé au serveur.
// Chaque champ porte aussi un id « totp-N » : Bitwarden repère les champs
// TOTP par leur id ou leur nom (vérification du 22/11 : seule la boîte
// « Action protégée » en avait un).
(function () {
  var nom = document.body.getAttribute("data-utilisateur");
  var champs = document.querySelectorAll('form input[name="code"][autocomplete="one-time-code"]');
  for (var i = 0; i < champs.length; i++) {
    if (!champs[i].id) { champs[i].id = "totp-" + (i + 1); }
    var f = champs[i].form;
    if (!nom || !f || f.querySelector('input[autocomplete="username"]')) { continue; }
    var u = document.createElement("input");
    u.type = "text";
    u.autocomplete = "username";
    u.value = nom;
    u.readOnly = true;
    u.hidden = true;
    u.tabIndex = -1;
    f.insertBefore(u, f.firstChild);
  }
})();


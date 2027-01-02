// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/38-server-away.js : serveur qui ne répond pas au moment d'envoyer.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Serveur coupé (SPEC § 573) : pendant une mise à jour de Mirador ou une
// coupure du réseau, « Enregistrer » menait à une page « Bad Gateway » ou à
// l'erreur du navigateur. Juste avant l'envoi, un petit fichier est demandé au
// serveur (en-têtes seuls). Pas de réponse : rien n'est envoyé, la page reste
// avec sa saisie, une boîte propose « Réessayer ».
// Rien n'est renvoyé tout seul. Coupure juste après l'essai : comme avant.
(function () {
  if (!window.fetch || !window.WeakMap || !window.HTMLDialogElement || !HTMLFormElement.prototype.requestSubmit) { return; }
  var ESSAI = "/static/icones/icone-192.png", DELAI = 8;
  var enCours = new WeakMap(), boite = null, texte = null, suite = null;
  // joignable : vrai si Mirador répond. 502, 503, 504 : le proxy est là, pas
  // Mirador ; 404 : pareil, le proxy a oublié sa route (ce fichier existe
  // toujours). Tout autre code : le serveur répondra lui-même à l'envoi.
  function joignable() {
    return fetch(ESSAI, { method: "HEAD", credentials: "same-origin", cache: "no-store", redirect: "manual", signal: delaiFetch(DELAI) })
      .then(function (r) { return [404, 502, 503, 504].indexOf(r.status) < 0; })
      .catch(function () { return false; });
  }
  function creer() {
    var h = document.createElement("h2"), aide = document.createElement("p"), ligne = document.createElement("div");
    var non = document.createElement("button"), oui = document.createElement("button");
    boite = document.createElement("dialog");
    boite.className = "code-boite serveur-absent";
    h.id = "serveur-absent-titre";
    h.textContent = T("Mirador ne répond pas");
    boite.setAttribute("aria-labelledby", h.id);
    aide.textContent = T("Rien n'a été envoyé. La page reste ouverte avec votre saisie. Mirador est peut-être en train de redémarrer, ou la connexion est coupée.");
    texte = document.createElement("p");
    texte.setAttribute("role", "status");
    ligne.className = "ligne";
    non.type = oui.type = "button";
    non.className = "secondaire";
    non.textContent = T("Fermer");
    oui.textContent = T("Réessayer");
    non.addEventListener("click", function () { boite.close(); });
    boite.addEventListener("close", function () { suite = null; });
    oui.addEventListener("click", function () {
      var s = suite;
      if (!s || oui.getAttribute("aria-disabled") === "true") { return; }
      oui.setAttribute("aria-disabled", "true");
      texte.textContent = T("Essai en cours…");
      joignable().then(function (la) {
        oui.removeAttribute("aria-disabled");
        if (suite !== s) { return; } // boîte fermée entre-temps
        if (!la) { texte.textContent = T("Toujours pas de réponse."); return; }
        boite.close();
        s();
      });
    });
    ligne.appendChild(non);
    ligne.appendChild(oui);
    [h, aide, texte, ligne].forEach(function (x) { boite.appendChild(x); });
    document.body.appendChild(boite);
    return oui;
  }
  var reessayer = null;
  // prevenir : la boîte ; « Réessayer » relance l'envoi avec le même bouton.
  function prevenir(f, b) {
    reessayer = reessayer || creer();
    // Code 2FA mis par 13-protected-actions.js : périmé d'ici là, redemandé.
    var code = f.querySelector('input[type="hidden"][name="code"]');
    if (code) { code.value = ""; }
    texte.textContent = "";
    suite = function () { envoyerForm(f, b); };
    if (!boite.open) { boite.showModal(); }
    reessayer.focus();
  }
  saisieForm.joignable = joignable;
  saisieForm.prevenirAbsent = prevenir;
  // Écouté le premier (capture), avant les confirmations et le code 2FA.
  // form[data-garde] : 39-changed-meanwhile.js s'en charge, avec sa relecture.
  document.addEventListener("submit", function (e) {
    var f = e.target, b = e.submitter;
    if (!f.matches || !f.closest("main") || f.matches("[data-garde]")) { return; }
    var methode = (b && b.getAttribute("formmethod")) || f.getAttribute("method") || "get";
    var cible = (b && b.getAttribute("formtarget")) || f.getAttribute("target") || "";
    if (methode.toLowerCase() !== "post" || (cible && cible !== "_self")) { return; }
    if (enCours.get(f) === "bon") { enCours.delete(f); return; }
    e.preventDefault();
    e.stopImmediatePropagation();
    if (enCours.get(f)) { return; } // second clic
    enCours.set(f, "essai");
    f.setAttribute("aria-busy", "true"); // son bloc n'est pas remplacé (pageRetenue)
    attentePage.partir();
    joignable().then(function (la) {
      enCours.delete(f);
      f.removeAttribute("aria-busy");
      attentePage.arreter();
      if (!la) { prevenir(f, b); return; }
      enCours.set(f, "bon");
      envoyerForm(f, b);
      // Champ refusé par le navigateur : l'envoi n'est pas parti.
      if (enCours.get(f) === "bon") { enCours.delete(f); }
    });
  }, true);
})();

// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/37-refused-form.js : formulaire refusé, saisie remise.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Formulaire refusé (SPEC § 569) : une valeur fausse ne fait plus tout
// retaper. À l'envoi, la saisie est notée dans l'onglet (sessionStorage) ; la
// page suivante la lit et l'efface aussitôt. Si elle porte un message de refus
// (data-refus), le même formulaire est rempli de nouveau, rien n'est envoyé.
// Jamais notés : mots de passe, codes, jetons, clés, champs « data-secret » et
// adresses qui contiennent un mot de passe.
// saisieForm : ce que 39-changed-meanwhile.js reprend d'ici.
var saisieForm = { note: null, refusee: false, base: null };
(function () {
  // Session finie pendant la saisie (SPEC § 571) : la page de connexion ne lit
  // pas la note, elle sert donc au retour ; pour le même compte seulement.
  var CLE = "mirador-saisie", DUREE = 600000, QUI = document.body.getAttribute("data-utilisateur");
  var SECRET = /(^|_)(code|jeton|token|cle|secret|mdp|passe|communaute|proxy)(_|$)/i, ADRESSE_SECRETE = /:\/\/[^\s/@]*:[^\s/@]*@/;
  var TEXTE = /^(text|search|url|email|tel|number|date|time|datetime-local|month|week|color|range)$/;
  function aCocher(c) { return c.type === "checkbox" || c.type === "radio"; }
  // Champ que l'on a le droit de noter et de remettre.
  function permis(c) {
    if (!c.name || c.disabled || c.readOnly || c.closest("[data-secret]") || c.hasAttribute("data-envoi-auto")) { return false; }
    if (aCocher(c) || c.tagName === "SELECT") { return true; }
    return (c.tagName === "TEXTAREA" || TEXTE.test(c.type)) && !SECRET.test(c.name);
  }
  // Le même formulaire d'une page à l'autre : son adresse et ses champs cachés
  // (action, numéro…), sans le jeton de la page ni le code 2FA.
  function signature(f) {
    var caches = Array.prototype.filter.call(f.elements, function (c) {
      return c.type === "hidden" && !/^(csrf|code|retour)$/.test(c.name) && !SECRET.test(c.name);
    }).map(function (c) { return c.name + "=" + c.value; });
    return (f.getAttribute("action") || location.pathname).replace(/[?#].*/, "") + " " + caches.sort().join("&");
  }
  function semblables(sig, doc) {
    return Array.prototype.filter.call((doc || document).querySelectorAll("main form"), function (f) {
      return (f.getAttribute("method") || "").toLowerCase() === "post" && signature(f) === sig;
    });
  }
  function valeur(c) {
    if (aCocher(c)) { return c.checked; }
    return c.multiple ? Array.prototype.map.call(c.selectedOptions, function (o) { return o.value; }) : c.value;
  }
  function poser(c, v) {
    if (aCocher(c)) { c.checked = !!v; }
    else if (c.multiple && Array.isArray(v)) { Array.prototype.forEach.call(c.options, function (o) { o.selected = v.indexOf(o.value) >= 0; }); }
    else if (c.tagName !== "SELECT" || Array.prototype.some.call(c.options, function (o) { return o.value === v; })) { c.value = v; }
  }
  function egal(a, b) { return JSON.stringify(a) === JSON.stringify(b); }
  // Nom du champ, valeur d'une case, rang parmi les champs du même nom.
  function champs(f) {
    var vus = {}, out = [];
    Array.prototype.forEach.call(f.elements, function (c) {
      if (!permis(c)) { return; }
      var k = c.name + (aCocher(c) ? "=" + c.value : "");
      vus[k] = (vus[k] || 0) + 1;
      out.push([k + "|" + vus[k], c]);
    });
    return out;
  }
  function prevenir(f, el, premier) {
    var boite = document.createElement("span"), b = document.createElement("button");
    boite.className = "saisie-remise";
    boite.textContent = el.getAttribute("data-refus") + " ";
    b.type = "button";
    b.className = "lien";
    b.textContent = el.getAttribute("data-refus-lien");
    b.addEventListener("click", function () { premier.focus(); premier.scrollIntoView({ block: "center" }); });
    boite.appendChild(b);
    el.appendChild(boite);
  }
  function remettre(note, el) {
    var fs = semblables(note.sig), f = fs[note.rang] || fs[0], premier = null;
    if (!f) { return; }
    // Deux passages : un champ peut en changer d'autres (« Type » d'une sonde).
    [true, false].forEach(function (premierPassage) {
      champs(f).forEach(function (x) {
        var c = x[1], v = note.champs[x[0]];
        if (v === undefined || egal(valeur(c), v)) { return; }
        poser(c, v);
        if (!egal(valeur(c), v)) { return; } // choix disparu de la liste
        premier = premier || c;
        c.dispatchEvent(new Event("input", { bubbles: true }));
        if (premierPassage) { c.dispatchEvent(new Event("change", { bubbles: true })); }
      });
    });
    if (!premier) { return; } // déjà remis par le serveur
    for (var d = f.closest("details"); d; d = d.parentElement && d.parentElement.closest("details")) { d.open = true; }
    for (d = premier.closest("details"); d && f.contains(d); d = d.parentElement.closest("details")) { d.open = true; }
    prevenir(f, el, premier);
  }
  var note = null;
  try {
    note = JSON.parse(sessionStorage.getItem(CLE) || "null");
    sessionStorage.removeItem(CLE);
  } catch (e) { note = null; /* stockage refusé : pas de reprise */ }
  var refus = document.querySelector("main > .message.erreur[data-refus]");
  if (note && note.qui === QUI && Date.now() - note.le < DUREE) {
    saisieForm.note = note;
    saisieForm.refusee = !!refus;
    if (refus) { remettre(note, refus); }
  }
  saisieForm.permis = permis;
  saisieForm.aCocher = aCocher;
  saisieForm.valeur = valeur;
  saisieForm.poser = poser;
  saisieForm.signature = signature;
  saisieForm.semblables = semblables;
  // Écouté sur la fenêtre, donc après tous les autres : un envoi arrêté
  // (confirmation, boîte du code 2FA) n'est pas noté.
  window.addEventListener("submit", function (e) {
    var f = e.target;
    if (e.defaultPrevented || !f.closest || !f.closest("main") || (f.getAttribute("method") || "").toLowerCase() !== "post") { return; }
    var out = {}, n = 0;
    champs(f).forEach(function (x) {
      var v = valeur(x[1]);
      if (typeof v === "string" && ADRESSE_SECRETE.test(v)) { return; }
      out[x[0]] = v;
      n++;
    });
    if (!n) { return; }
    var sig = signature(f);
    try { sessionStorage.setItem(CLE, JSON.stringify({ le: Date.now(), qui: QUI, sig: sig, rang: semblables(sig).indexOf(f), champs: out, depart: saisieForm.base && saisieForm.base(f) })); } catch (err) { /* trop gros ou refusé : pas de reprise */ }
  });
})();

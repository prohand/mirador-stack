// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/34-integrations-search.js : recherche instantanée de la page Intégrations.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Intégrations (retour du 21/12, SPEC § 258.7) : la recherche agit dès la
// première lettre, sans recharger la page. Chaque carte et chaque tuile
// porte son texte (data-cherche) ; une famille dont plus rien ne reste est
// cachée, avec son lien du sommaire. Le texte va dans l'adresse (?q=) :
// retour arrière et lien copié gardent la recherche. Sans JavaScript, le
// formulaire est envoyé au serveur (même filtre, calculé là-bas).
(function () {
  var champ = document.querySelector("[data-int-cherche]");
  if (!champ) { return; }
  var sections = document.querySelectorAll("[data-int-famille]");
  var aucune = document.querySelector("[data-int-aucune]");
  // Comparaison sans accents ni majuscules : « telegram » trouve « Télégram ».
  function simple(s) {
    return (s || "").toLowerCase().normalize("NFD").replace(/[\u0300-\u036f]/g, "");
  }
  // Page déjà filtrée par le serveur (lien avec ?q=, ou envoi sans
  // JavaScript) : seules ses cartes sont là. Un texte qui n'affine plus le
  // premier (effacé, autre mot) redemande la page entière au serveur.
  var initial = simple(champ.value.trim());
  var attente = 0;
  var CLE = "mirador-int-cherche";
  // Page redemandée par la frappe : on continue d'écrire au même endroit.
  try {
    if (sessionStorage.getItem(CLE)) {
      sessionStorage.removeItem(CLE);
      champ.focus();
      champ.setSelectionRange(champ.value.length, champ.value.length);
    }
  } catch (e) { /* stockage refusé : pas de reprise du focus */ }
  function recharger() {
    attente = setTimeout(function () {
      try { sessionStorage.setItem(CLE, "1"); } catch (e) { /* rien */ }
      var u = new URL(location.href);
      if (champ.value.trim()) { u.searchParams.set("q", champ.value.trim()); } else { u.searchParams.delete("q"); }
      location.replace(u.pathname + u.search);
    }, 400);
  }
  function filtrer() {
    // Texte revenu à ce que la page montre : le rechargement prévu n'a plus
    // lieu d'être (SPEC § 274).
    clearTimeout(attente);
    var q = simple(champ.value.trim());
    if (initial && q.indexOf(initial) < 0) { recharger(); return; }
    var visibles = 0;
    Array.prototype.forEach.call(sections, function (sec) {
      var titre = simple(sec.getAttribute("data-int-famille"));
      var reste = 0;
      sec.querySelectorAll("[data-cherche]").forEach(function (el) {
        var ok = q === "" || simple(el.getAttribute("data-cherche") + " " + titre).indexOf(q) >= 0;
        el.hidden = !ok;
        if (ok) { reste++; }
      });
      // Grille ou rangée de tuiles vide : cachée aussi (pas de trou).
      sec.querySelectorAll(".int-grille, .int-tuiles").forEach(function (g) {
        g.hidden = !g.querySelector("[data-cherche]:not([hidden])");
      });
      // Propositions repliées (SPEC § 271) : ouvertes pendant une recherche,
      // cachées si elle n'en garde aucune ; refermées quand elle est effacée.
      sec.querySelectorAll("details.int-a-ajouter").forEach(function (d) {
        d.hidden = !d.querySelector("[data-cherche]:not([hidden])");
        d.open = q !== "" || d.hasAttribute("data-ouvert");
      });
      sec.hidden = reste === 0;
      var lien = document.querySelector('[data-int-lien="' + sec.id + '"]');
      if (lien) { lien.hidden = reste === 0; }
      visibles += reste;
    });
    if (aucune) { aucune.hidden = visibles > 0 || sections.length === 0; }
    // « Repéré sur vos machines » (SPEC § 259.3) : caché pendant une
    // recherche, comme le fait le serveur.
    var sugg = document.querySelector(".int-suggestions");
    if (sugg) { sugg.hidden = q !== ""; }
    if (window.history && history.replaceState && window.URLSearchParams) {
      var u = new URL(location.href);
      if (champ.value.trim()) { u.searchParams.set("q", champ.value.trim()); } else { u.searchParams.delete("q"); }
      history.replaceState(history.state, "", u.pathname + u.search + u.hash);
    }
  }
  champ.addEventListener("input", filtrer);
  // Entrée : rien à envoyer, le filtre est déjà appliqué.
  champ.form.addEventListener("submit", function (e) { e.preventDefault(); filtrer(); });
  // Échap vide le champ.
  champ.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && champ.value) { champ.value = ""; filtrer(); }
  });
})();

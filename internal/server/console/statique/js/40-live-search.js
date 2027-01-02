// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/40-live-search.js : recherche dès la frappe (data-envoi-frappe) sans recharger la page.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Recherche qui agit dès la frappe (SPEC § 249.8 et 574) : après 0,35 s sans
// frappe, la page est demandée en fond avec le texte cherché, et seules ses
// zones marquées data-zone-recherche="nom" sont remplacées. Le champ n'est
// jamais touché : le clavier du téléphone reste ouvert, aucune lettre n'est
// perdue. Avant, toute la page se rechargeait. Entrée cherche tout de suite.
// Sans JavaScript : le bouton « Filtrer ».
(function () {
  if (!window.fetch || !window.DOMParser || !window.history || !history.replaceState) { return; }
  var minuterie = 0, numero = 0, faite = null, dit = null;
  function champ(ev) {
    var c = ev.target;
    return c && c.matches && c.matches("input[data-envoi-frappe]") && c.form ? c : null;
  }
  // adresse : celle que le formulaire (GET) aurait ouverte, sans les champs vides.
  function adresse(f) {
    var u = new URL(f.getAttribute("action") || location.pathname, location.href), p = new URLSearchParams();
    new FormData(f).forEach(function (v, k) { if (typeof v === "string" && v.trim() !== "") { p.append(k, v); } });
    return u.pathname + (p.toString() ? "?" + p : "");
  }
  // garderFiltres : l'adresse à afficher, avec les filtres instantanés déjà
  // tapés (« ft-… », voir 33-filters-in-url.js), inconnus du formulaire.
  function garderFiltres(url) {
    var u = new URL(url, location.href);
    new URLSearchParams(location.search).forEach(function (v, k) {
      if (/^(ft-|fparc$|falertes$)/.test(k) && !u.searchParams.has(k)) { u.searchParams.set(k, v); }
    });
    return u.pathname + u.search;
  }
  // dire : pour les lecteurs d'écran, qui ne voient pas la liste changer.
  function dire() {
    if (!dit) {
      dit = document.createElement("p");
      dit.className = "masque-visuel";
      dit.setAttribute("role", "status");
      document.querySelector("main").appendChild(dit);
    }
    dit.textContent = "";
    setTimeout(function () { dit.textContent = T("Liste à jour"); }, 50);
  }
  function chercher(c) {
    clearTimeout(minuterie);
    var f = c.form, url = adresse(f), n = ++numero;
    if (url === faite || garderFiltres(url) === location.pathname + location.search) { return; }
    fetch(url, { headers: { "X-Requested-With": "mirador" }, credentials: "same-origin", cache: "no-store", signal: delaiFetch(20) })
      .then(function (r) {
        // Session finie, erreur : la page entière le dira.
        if (!r.ok || r.redirected) { if (n === numero) { f.submit(); } return null; }
        return r.text();
      })
      .then(function (html) {
        if (html === null || n !== numero) { return; } // une lettre de plus depuis
        if (pageRetenue()) { minuterie = setTimeout(function () { chercher(c); }, 1000); return; } // formulaire en attente : plus tard
        // Lu par DOMParser : aucun script n'y est exécuté.
        var doc = new DOMParser().parseFromString(html, "text/html");
        var zones = document.querySelectorAll("main [data-zone-recherche]");
        var neuves = Array.prototype.map.call(zones, function (z) { return doc.querySelector('[data-zone-recherche="' + z.getAttribute("data-zone-recherche") + '"]'); });
        if (!zones.length || neuves.indexOf(null) >= 0) { f.submit(); return; }
        zones.forEach(function (z, i) { z.className = neuves[i].className; z.innerHTML = neuves[i].innerHTML; });
        // L'adresse suit : lien copié, retour arrière et mise à jour en fond
        // gardent la recherche.
        faite = url;
        history.replaceState(history.state, "", garderFiltres(url));
        document.dispatchEvent(new Event("mirador:fragment"));
        dire();
      })
      .catch(function () { /* serveur absent : la liste d'avant reste, la frappe suivante réessaie */ });
  }
  document.addEventListener("input", function (ev) {
    var c = champ(ev);
    if (!c) { return; }
    numero++; // la réponse en route n'est plus la bonne
    clearTimeout(minuterie);
    minuterie = setTimeout(function () { chercher(c); }, 350);
  });
  document.addEventListener("keydown", function (ev) {
    var c = ev.key === "Enter" && !ev.isComposing ? champ(ev) : null;
    if (!c) { return; }
    ev.preventDefault();
    chercher(c);
  });
})();

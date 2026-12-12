// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/03-blocs-recharges.js : blocs rechargés en fond (data-rafraichir), « Vérifier maintenant », compte à rebours de la page Alertes.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/LISEZMOI.md). Mode strict donné par 01-base.js.

  // Menus d'action ouverts (Acquitter ▾, Silence ▾, Colonnes, ⋯) : pas de
  // rechargement, il les refermerait sous le doigt (SPEC § 182, revue de
  // l'interface du 10/12).
  var MENUS = "details.menu-silence[open], details.menu-action[open], details.colonnes[open], details.logs-menu[open]";
  // cleDetails : clé stable d'un <details> d'une zone, pour rouvrir après
  // rechargement ceux que l'on avait ouverts (ou refermer ceux que l'on
  // avait fermés) : id, data-cle, sinon le titre de son résumé (premier
  // <strong>, <h2>, <h3> ou <a>, sans les compteurs qui changent). Le rang
  // parmi les mêmes clés départage les doublons.
  function cleDetails(d) {
    if (d.id) { return "#" + d.id; }
    if (d.getAttribute("data-cle")) { return "c:" + d.getAttribute("data-cle"); }
    var s = d.querySelector("summary"), t = "";
    if (s) {
      var titre = s.querySelector("strong, h2, h3, a");
      t = (titre || s).textContent.replace(/\s+/g, " ").trim().slice(0, 80);
    }
    return d.className + "|" + t;
  }
  function etatDetails(zone) {
    var etat = {}, vus = {};
    zone.querySelectorAll("details").forEach(function (d) {
      var c = cleDetails(d);
      vus[c] = (vus[c] || 0) + 1;
      etat[c + "|" + vus[c]] = d.open;
    });
    return etat;
  }
  function remettreDetails(zone, etat) {
    var vus = {};
    zone.querySelectorAll("details").forEach(function (d) {
      var c = cleDetails(d);
      vus[c] = (vus[c] || 0) + 1;
      var v = etat[c + "|" + vus[c]];
      if (v !== undefined && d.open !== v) { d.open = v; }
    });
  }
  // cleFocus : de quoi retrouver l'élément qui a le focus dans le nouveau
  // contenu (id, sinon balise + lien / nom / valeur, et son rang).
  function cleFocus(zone) {
    var a = document.activeElement;
    if (!a || a === document.body || !zone.contains(a) || !window.CSS || !CSS.escape) { return null; }
    if (a.id) { return { sel: "#" + CSS.escape(a.id), rang: 0 }; }
    var sel = a.tagName.toLowerCase();
    ["href", "name", "value"].forEach(function (n) {
      var v = a.getAttribute(n);
      if (v !== null) { sel += "[" + n + '="' + CSS.escape(v) + '"]'; }
    });
    var tous = Array.prototype.slice.call(zone.querySelectorAll(sel));
    return { sel: sel, rang: Math.max(0, tous.indexOf(a)) };
  }
  function remettreFocus(zone, f) {
    if (!f) { return; }
    var el = zone.querySelectorAll(f.sel)[f.rang];
    if (el && el.focus) { el.focus({ preventScroll: true }); }
  }
  function recharger(z) {
    if (document.hidden || z.enCours) { return; }
    // Pas de rechargement pendant une saisie ou un menu ouvert dans la zone
    // (filtre et colonnes de la vue d'ensemble) : il reviendra au tour suivant.
    var actif = document.activeElement;
    if ((actif && z.el.contains(actif) && actif.matches("input, select, textarea")) || z.el.querySelector(MENUS) || z.el.matches(".edition-accueil") || z.el.querySelector(".edition-accueil")) { return; }
    z.enCours = true;
    z.dernier = Date.now();
    fetch(z.url, { headers: { "X-Requested-With": "mirador" }, credentials: "same-origin" })
      .then(function (r) {
        if (r.status === 401) { window.location = "/login"; return null; }
        return r.ok ? r.text() : null;
      })
      .then(function (html) {
        // Rien de changé : on ne touche à rien (ni focus, ni menus, ni
        // défilement d'un tableau) — SPEC § 182 (revue de l'interface du 10/12).
        if (html === null || html === z.html) { return; }
        // Un menu a pu s'ouvrir pendant la requête : on garde l'ancien contenu.
        if (z.el.querySelector(MENUS)) { return; }
        var ouverts = etatDetails(z.el), focus = cleFocus(z.el);
        // Le fragment vient du serveur (échappé par html/template) ; la CSP
        // interdit de toute façon les scripts qu'il pourrait contenir.
        z.el.innerHTML = html;
        z.html = html;
        remettreDetails(z.el, ouverts);
        remettreFocus(z.el, focus);
        document.dispatchEvent(new Event("mirador:fragment"));
      })
      .catch(function () {})
      .finally(function () { z.enCours = false; });
  }
  document.querySelectorAll("[data-rafraichir]").forEach(function (el) {
    var s = parseInt(el.getAttribute("data-intervalle") || "30", 10);
    if (s < 10) { s = 10; }
    // html : dernier fragment reçu (vide au départ : la page vient du
    // serveur, mais le script a pu la retoucher, tri ou cartes).
    var z = { el: el, url: el.getAttribute("data-rafraichir"), enCours: false, s: s, dernier: Date.now(), html: "" };
    zones.push(z);
    setInterval(function () { recharger(z); }, s * 1000);
  });
  // Retour sur l'onglet : rechargé seulement si le dernier rechargement
  // date de plus d'un intervalle (avant : une requête à chaque passage
  // d'un onglet à l'autre).
  document.addEventListener("visibilitychange", function () {
    if (document.hidden) { return; }
    zones.forEach(function (z) { if (Date.now() - z.dernier >= z.s * 1000) { recharger(z); } });
  });
  // « mirador:rafraichir » : zones rechargées tout de suite (résultat de
  // « Vérifier maintenant » sur la page Alertes, SPEC § 184).
  document.addEventListener("mirador:rafraichir", function () {
    zones.forEach(function (z) { recharger(z); });
  });
})();

// « Vérifier maintenant » sur une ligne de la page Alertes (SPEC § 184) :
// la demande part sans recharger la page ; l'état est lu chaque seconde
// (petit JSON, 30 s au plus), puis la liste est rechargée une fois et le
// résultat écrit au-dessus. Sans script : formulaire classique.
(function () {
  var csrf = document.body.getAttribute("data-csrf") || "";
  var zoneMessage = document.querySelector("[data-verif-message]");
  function message(texte, classe) {
    if (!zoneMessage || !texte) { return; }
    zoneMessage.textContent = texte;
    zoneMessage.className = "message " + (classe === "ok" ? "ok" : classe === "attention" ? "attention" : "");
    zoneMessage.hidden = false;
  }
  var suivies = {};
  function suivre(machine) {
    if (suivies[machine]) { return; }
    var fin = Date.now() + 35000;
    suivies[machine] = true;
    function tour() {
      if (Date.now() > fin) { delete suivies[machine]; document.dispatchEvent(new Event("mirador:rafraichir")); return; }
      fetch("/machines/" + encodeURIComponent(machine) + "/verify", { headers: { "X-Requested-With": "mirador" }, credentials: "same-origin" })
        .then(function (r) { return r.ok ? r.json() : null; })
        .then(function (r) {
          if (r && r.etat && r.etat !== "attente") {
            delete suivies[machine];
            message(r.message, r.classe);
            document.dispatchEvent(new Event("mirador:rafraichir"));
            return;
          }
          setTimeout(tour, 1000);
        })
        .catch(function () { setTimeout(tour, 2000); });
    }
    setTimeout(tour, 800);
  }
  document.addEventListener("submit", function (e) {
    var f = e.target;
    if (!f.matches || !f.matches("form[data-verifier-vite]") || !window.fetch) { return; }
    e.preventDefault();
    var machine = f.getAttribute("data-verifier-vite");
    var b = f.querySelector("button");
    if (b) { b.disabled = true; b.textContent = "↻ " + T("Vérification…"); }
    fetch(f.getAttribute("action"), { method: "POST", body: new URLSearchParams(new FormData(f)), credentials: "same-origin",
      headers: { "X-CSRF": csrf, "X-Requested-With": "mirador" } })
      .then(function (r) {
        if (r.status === 401) { window.location = "/login"; return null; }
        // Réponse qui n'est pas celle de mirador (proxy devant, jeton refusé,
        // page d'erreur) : la cause est dite, au lieu de « connexion ? ».
        var type = r.headers.get("Content-Type") || "";
        if (type.indexOf("application/json") < 0) {
          return r.text().then(function (txt) {
            var court = txt.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ").trim().slice(0, 160);
            return { ok: false, message: T("Réponse inattendue du serveur") + " (HTTP " + r.status + (court ? " : " + court : "") + ")" };
          });
        }
        return r.json();
      })
      .then(function (r) {
        if (!r) { return; }
        if (!r.ok) {
          message(r.message, "attention");
          if (b) { b.disabled = false; b.textContent = "↻ " + T("Vérifier"); }
          return;
        }
        message(r.message, "");
        suivre(machine);
      })
      .catch(function () {
        message(T("Vérification impossible (connexion ?)"), "attention");
        if (b) { b.disabled = false; b.textContent = "↻ " + T("Vérifier"); }
      });
  });
  // Liste rechargée (toutes les 30 s ou autre onglet) avec une vérification
  // encore en attente : elle est suivie aussi.
  function reprendre() {
    document.querySelectorAll("[data-verif-attente]").forEach(function (el) { suivre(el.getAttribute("data-verif-attente")); });
  }
  document.addEventListener("mirador:fragment", reprendre);
  reprendre();
})();

// Compte à rebours « prochain contrôle dans 42 s » (page Alertes, SPEC
// § 184) : secondes restantes données par le serveur à l'affichage (pas
// d'écart d'horloge avec le navigateur), puis l'intervalle de la règle à
// chaque échéance. Aucune requête.
(function () {
  function texte(s) {
    if (s < 60) { return s + " s"; }
    if (s < 3600) { return Math.floor(s / 60) + " min " + ("0" + (s % 60)).slice(-2) + " s"; }
    return Math.floor(s / 3600) + " h " + ("0" + Math.floor((s % 3600) / 60)).slice(-2);
  }
  var gabarit = T("prochain contrôle dans %s");
  function tic() {
    if (document.hidden) { return; }
    var maintenant = Date.now();
    document.querySelectorAll("[data-prochain]").forEach(function (el) {
      if (!el.miradorEcheance) { el.miradorEcheance = maintenant + parseInt(el.getAttribute("data-prochain"), 10) * 1000; }
      var tous = parseInt(el.getAttribute("data-tous"), 10) * 1000;
      var reste = el.miradorEcheance - maintenant;
      if (reste < -2000 && tous > 0) { // échéance passée (contrôle fait) : la suivante
        while (reste < 0) { el.miradorEcheance += tous; reste += tous; }
      }
      el.textContent = reste <= 0 ? T("contrôle en cours…") : gabarit.replace("%s", texte(Math.ceil(reste / 1000)));
    });
  }
  tic(); // dès l'affichage, puis chaque seconde et à chaque liste rechargée
  setInterval(tic, 1000);
  document.addEventListener("mirador:fragment", tic);
})();


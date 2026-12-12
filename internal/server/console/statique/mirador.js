// SPDX-License-Identifier: GPL-3.0-or-later
// mirador : petit script sans dépendance (CSP stricte : aucun script en ligne).
//  - data-confirmer="…" sur un bouton : demande confirmation avant d'envoyer ;
//  - data-rafraichir="URL" sur un élément : son contenu HTML est rechargé
//    toutes les data-intervalle secondes (défaut 30), en pause quand
//    l'onglet est caché (aucune requête inutile) ;
//  - data-choix-fournisseur : montre les champs du fournisseur DNS choisi ;
//  - graphiques : voir graphes.js.
"use strict";
// T : texte traduit quand l'interface est en anglais (SPEC § 159) ; le
// français sert de clé (i18n-en.js, chargé avant ce script).
var T = function (s) { var d = window.MIRADOR_EN; return (d && d[s]) || s; };
// mettre : les valeurs à la place des %s / %d d'un texte traduit, dans
// l'ordre : mettre(texte traduit, 3, "web") pour « %d sur %s » → « 3 sur web ».
// (Fonction et pas replace("%s", …) : un « $ » dans une valeur reste tel quel.)
var mettre = function (t) {
  var v = arguments, i = 1;
  return t.replace(/%[sd]/g, function () { return String(v[i++]); });
};
// echapLibre : Échap n'a pas déjà servi à fermer une boîte (code 2FA,
// « Aller à » Ctrl+K, panneau de détail). Au moment de la touche, la boîte
// est encore ouverte : elle se ferme juste après. SPEC § 182 (revue de
// l'interface du 10/12) : Échap quittait aussi « Modifier le menu ».
var echapLibre = function (e) {
  return !e.defaultPrevented && !document.querySelector("dialog[open], .panneau-detail:not([hidden])");
};

document.addEventListener("click", function (e) {
  var b = e.target.closest("[data-confirmer]");
  if (b && !window.confirm(b.getAttribute("data-confirmer"))) {
    e.preventDefault();
  }
});

// Menu latéral : bouton replier / déplier. Sur grand écran, le choix est
// retenu dans le navigateur (localStorage) et l'emporte sur le réglage
// « menu replié par défaut » ; sur téléphone, le bouton ouvre ou ferme le
// menu (déroulant en haut).
(function () {
  var appli = document.getElementById("appli");
  var bouton = document.querySelector("[data-replier]");
  if (!appli || !bouton) { return; }
  var petit = window.matchMedia ? window.matchMedia("(max-width: 640px)") : { matches: false };
  // Tablette (641-899 px) : menu à gauche replié en icônes, sans toucher au
  // choix retenu pour le grand écran (audit du 19/11 : la tablette avait la
  // barre du bas du téléphone).
  var tablette = window.matchMedia ? window.matchMedia("(min-width: 641px) and (max-width: 899px)") : { matches: false };
  var cle = "mirador.menu.replie";
  try {
    var v = window.localStorage.getItem(cle);
    if (v === "1") { appli.classList.add("replie"); }
    if (v === "0") { appli.classList.remove("replie"); }
  } catch (e) { /* stockage indisponible : réglage du serveur */ }
  var choixGrand = appli.classList.contains("replie");
  function suivreTablette() {
    if (tablette.matches) { appli.classList.add("replie"); } else { appli.classList.toggle("replie", choixGrand); }
  }
  suivreTablette();
  if (tablette.addEventListener) { tablette.addEventListener("change", suivreTablette); }
  bouton.addEventListener("click", function () {
    if (petit.matches) {
      appli.classList.toggle("ouvert");
      bouton.setAttribute("aria-expanded", appli.classList.contains("ouvert") ? "true" : "false");
      return;
    }
    var replie = appli.classList.toggle("replie");
    if (tablette.matches) { return; }   // déplié à la demande, pas retenu
    choixGrand = replie;
    try { window.localStorage.setItem(cle, replie ? "1" : "0"); } catch (e) { /* rien */ }
  });
})();

(function () {
  var zones = [];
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

// Liste qui s'envoie seule quand on la change (data-envoyer) : largeur d'un
// panneau dans l'éditeur de tableaux.
document.addEventListener("change", function (e) {
  var s = e.target.closest("[data-envoyer]");
  if (s && s.form) { if (s.form.requestSubmit) { s.form.requestSubmit(); } else { s.form.submit(); } }
});

// Éditeur de tableaux : glisser-déposer des panneaux (d'une rangée à
// l'autre) et des rangées (par leur poignée). Au lâcher, le nouvel ordre est
// envoyé par un formulaire ordinaire (jeton CSRF compris) : le serveur
// vérifie que chaque rangée et chaque panneau y sont une fois et une seule.
(function () {
  var ed = document.querySelector("[data-editeur]");
  var form = document.getElementById("form-ordre");
  if (!ed || !form) { return; }
  var glisse = null, type = "", bouge = false;
  ed.addEventListener("dragstart", function (e) {
    var el = e.target.closest ? e.target.closest("[data-glisser]") : null;
    if (!el) { return; }
    type = el.getAttribute("data-glisser");
    glisse = type === "rangee" ? el.closest(".ed-rangee") : el;
    glisse.classList.add("glisse");
    bouge = false;
    e.dataTransfer.effectAllowed = "move";
    try { e.dataTransfer.setData("text/plain", "mirador"); } catch (x) { /* rien */ }
  });
  ed.addEventListener("dragover", function (e) {
    if (!glisse) { return; }
    e.preventDefault();
    if (type === "panneau") {
      var zone = e.target.closest("[data-zone]");
      if (!zone) { return; }
      var cible = e.target.closest("[data-glisser=panneau]");
      if (cible && cible !== glisse) {
        var b = cible.getBoundingClientRect();
        zone.insertBefore(glisse, e.clientX < b.left + b.width / 2 ? cible : cible.nextSibling);
        bouge = true;
      } else if (!cible && glisse.parentNode !== zone) {
        var vide = zone.querySelector(".vide");
        if (vide) { vide.remove(); }
        zone.appendChild(glisse);
        bouge = true;
      }
    } else {
      var r = e.target.closest(".ed-rangee");
      if (!r || r === glisse) { return; }
      var br = r.getBoundingClientRect();
      ed.insertBefore(glisse, e.clientY < br.top + br.height / 2 ? r : r.nextSibling);
      bouge = true;
    }
  });
  function finir() {
    if (!glisse) { return; }
    glisse.classList.remove("glisse");
    glisse = null;
    if (!bouge) { return; }
    var blocs = [];
    ed.querySelectorAll(".ed-rangee").forEach(function (r) {
      var ids = [];
      r.querySelectorAll("[data-glisser=panneau]").forEach(function (p) { ids.push(p.getAttribute("data-id")); });
      blocs.push(r.getAttribute("data-rangee") + ":" + ids.join(","));
    });
    form.elements.ordre.value = blocs.join("|");
    form.submit();
  }
  ed.addEventListener("drop", function (e) { e.preventDefault(); finir(); });
  ed.addEventListener("dragend", finir);
})();

// Éditeur de panneau : vérification en direct des requêtes (erreur en
// français, séries, exemple, explication, étiquettes cliquables pour la
// légende, unité proposée) et assistant « sans PromQL ». Tout ce qui vient
// du serveur est inséré comme TEXTE (textContent), jamais comme HTML.
(function () {
  var csrf = document.body.getAttribute("data-csrf") || "";
  function poster(url, donnees) {
    return fetch(url, { method: "POST", body: new URLSearchParams(donnees), credentials: "same-origin",
      headers: { "X-CSRF": csrf, "X-Requested-With": "mirador" } })
      .then(function (r) { return r.json(); });
  }
  function el(tag, classe, texte) {
    var e = document.createElement(tag);
    if (classe) { e.className = classe; }
    if (texte) { e.textContent = texte; }
    return e;
  }
  function remplir(select, valeurs, vide) {
    select.textContent = "";
    var o = el("option", "", vide); o.value = ""; select.appendChild(o);
    valeurs.forEach(function (v) { var x = el("option", "", v); x.value = v; select.appendChild(x); });
  }
  var minuteurs = {};
  function verifier(ta) {
    var i = ta.getAttribute("data-ligne");
    var aide = document.querySelector('[data-aide="' + i + '"]');
    if (!aide) { return; }
    var expr = ta.value.trim();
    if (!expr) { aide.textContent = ""; return; }
    var champUnite = ta.form && ta.form.elements.unite;
    poster(ta.getAttribute("data-verifier"), { expr: expr, unite: champUnite ? champUnite.value : "" }).then(function (r) {
      aide.textContent = "";
      if (!r.ok) {
        aide.appendChild(el("p", "erreur-texte", "✕ " + (r.erreur || T("requête refusée"))));
        if (r.explication) { aide.appendChild(el("p", "explication", r.explication)); }
        return;
      }
      aide.appendChild(el("p", "ok-texte", "✓ " + mettre(T("%d série(s)"), r.series) + (r.exemple ? " · " + mettre(T("exemple : %s"), r.exemple) : "")));
      if (r.explication) { aide.appendChild(el("p", "explication", r.explication)); }
      if (r.etiquettes && r.etiquettes.length) {
        var p = el("p", "etiquettes", T("Légende :") + " ");
        var leg = ta.form.elements["legende" + i];
        r.etiquettes.forEach(function (e) {
          var b = el("button", "puce-etiquette", e.nom);
          b.type = "button";
          b.title = mettre(T("Ajouter %s à la légende (ex. %s)"), "{{" + e.nom + "}}", e.valeurs.join(", "));
          b.addEventListener("click", function () {
            if (leg) { leg.value = (leg.value ? leg.value + " " : "") + "{{" + e.nom + "}}"; }
          });
          p.appendChild(b);
        });
        aide.appendChild(p);
      }
      if (r.unite && champUnite && champUnite.value !== r.unite) {
        var u = el("p", "unite-proposee", mettre(T("Unité proposée : %s"), r.unite_nom || r.unite) + " ");
        var bu = el("button", "secondaire petit", T("Appliquer"));
        bu.type = "button";
        bu.addEventListener("click", function () { champUnite.value = r.unite; verifier(ta); });
        u.appendChild(bu);
        aide.appendChild(u);
      }
    }).catch(function () { aide.textContent = T("Vérification impossible (connexion ?)"); });
  }
  document.querySelectorAll("textarea[data-verifier]").forEach(function (ta) {
    var i = ta.getAttribute("data-ligne");
    ta.addEventListener("input", function () {
      clearTimeout(minuteurs[i]);
      minuteurs[i] = setTimeout(function () { verifier(ta); }, 700);
    });
    if (ta.value.trim()) { verifier(ta); }
  });

  var a = document.querySelector("[data-assistant]");
  if (!a) { return; }
  function q(n) { return a.querySelector('[data-a="' + n + '"]'); }
  var base = "/dashboards/" + encodeURIComponent(a.getAttribute("data-tableau"));
  var etiquettes = [];
  q("metrique").addEventListener("change", function () {
    var opt = this.options[this.selectedIndex];
    q("calcul").value = opt && opt.getAttribute("data-compteur") ? "debit" : "valeur";
    remplir(q("par"), [], T("(rien : une seule valeur)"));
    remplir(q("filtre_etiquette"), [], T("(aucun)"));
    remplir(q("filtre_valeur"), [], "—");
    if (!this.value) { return; }
    // En-tête X-Requested-With (401 au lieu de la page de connexion) et
    // échec dit à l'utilisateur : SPEC § 182 (revue de l'interface du 10/12).
    var err = q("erreur");
    if (err) { err.hidden = true; }
    fetch(base + "/labels?metrique=" + encodeURIComponent(this.value), { headers: { "X-Requested-With": "mirador" }, credentials: "same-origin" })
      .then(function (r) {
        if (r.status === 401) { window.location = "/login"; return null; }
        if (!r.ok) { throw new Error(String(r.status)); }
        return r.json();
      })
      .then(function (d) {
        if (!d) { return; }
        etiquettes = d.etiquettes || [];
        var noms = etiquettes.map(function (e) { return e.nom; });
        remplir(q("par"), noms, T("(rien : une seule valeur)"));
        remplir(q("filtre_etiquette"), noms, T("(aucun)"));
        if (noms.indexOf("instance") >= 0) { q("par").value = "instance"; }
      }).catch(function () {
        if (err) { err.textContent = T("Étiquettes de la métrique illisibles (connexion ?)"); err.hidden = false; }
      });
  });
  q("filtre_etiquette").addEventListener("change", function () {
    var nom = this.value, e = null;
    etiquettes.forEach(function (x) { if (x.nom === nom) { e = x; } });
    remplir(q("filtre_valeur"), e ? e.valeurs : [], "—");
  });
  q("generer").addEventListener("click", function () {
    var d = { metrique: q("metrique").value, calcul: q("calcul").value, combiner: q("combiner").value, par: q("par").value,
      filtre_etiquette: q("filtre_etiquette").value, filtre_valeur: q("filtre_valeur").value };
    if (q("filtres_tableau").checked) { d.filtres_tableau = "1"; }
    poster(base + "/build", d).then(function (r) {
      var err = q("erreur");
      if (r.erreur) { err.textContent = r.erreur; err.hidden = false; return; }
      err.hidden = true;
      var zones = document.querySelectorAll("textarea[data-verifier]"), ta = null;
      zones.forEach(function (z) { if (!ta && !z.value.trim()) { ta = z; } });
      if (!ta) { ta = zones[zones.length - 1]; }
      ta.value = r.expr;
      var leg = ta.form.elements["legende" + ta.getAttribute("data-ligne")];
      if (leg && r.legende) { leg.value = r.legende; }
      var u = ta.form.elements.unite;
      if (u && r.unite !== undefined) { u.value = r.unite || ""; }
      verifier(ta);
      ta.focus();
    }).catch(function () {});
  });
})();

// miradorMenuTri : menu « Trier » (téléphone) des tableaux triés par clé
// « colonne:sens » (parc, alertes en cours). En cartes, leurs titres de
// colonnes sont cachés : sans ce menu, plus de tri possible. Un seul menu
// par tableau, réutilisé après un rechargement du bloc. Caché sur
// ordinateur (CSS .tri-cartes). SPEC § 182 (revue de l'interface, A6).
function miradorMenuTri(table, valeur, choisir) {
  var avant = table.closest(".defile") || table, lab = avant.previousElementSibling, sel;
  if (lab && lab.classList.contains("tri-cartes")) {
    sel = lab.querySelector("select");
  } else {
    lab = document.createElement("label");
    lab.className = "tri-cartes";
    lab.appendChild(document.createTextNode(T("Trier") + " "));
    sel = document.createElement("select");
    var o = document.createElement("option");
    o.value = ""; o.textContent = T("ordre de la page");
    sel.appendChild(o);
    table.querySelectorAll("th[data-tri]").forEach(function (th) {
      var nom = th.textContent.trim();
      [["asc", " ↑"], ["desc", " ↓"]].forEach(function (x) {
        var opt = document.createElement("option");
        opt.value = th.getAttribute("data-tri") + ":" + x[0]; opt.textContent = nom + x[1];
        sel.appendChild(opt);
      });
    });
    sel.addEventListener("change", function () { choisir(sel.value); });
    lab.appendChild(sel);
    avant.parentNode.insertBefore(lab, avant);
  }
  if (sel.value !== valeur) { sel.value = valeur; }
}

// Vue d'ensemble : tri par colonne, filtre et colonnes masquées du tableau
// des machines. Les choix sont retenus dans le navigateur et ré-appliqués
// après chaque rechargement du tableau (toutes les minutes).
(function () {
  var cleTri = "mirador.parc.tri", cleCol = "mirador.parc.colonnes", cleEtat = "mirador.parc.etat";
  var filtre = "";
  function lire(cle, defaut) {
    try { var v = window.localStorage.getItem(cle); return v === null ? defaut : v; } catch (e) { return defaut; }
  }
  function ecrire(cle, v) { try { window.localStorage.setItem(cle, v); } catch (e) { /* rien */ } }
  function appliquer() {
    var zone = document.querySelector("[data-parc]");
    var table = zone && zone.querySelector("table.parc");
    if (!table) { chaleur([], false); return; }
    // Titres triables : un vrai bouton dans chaque titre (clavier compris).
    table.querySelectorAll("th[data-tri]").forEach(function (th) {
      if (th.querySelector("button")) { return; }
      var b = document.createElement("button");
      b.type = "button";
      b.textContent = th.textContent;
      th.textContent = "";
      th.appendChild(b);
    });
    // Tri : « colonne:sens » ; vide = ordre du serveur (les plus en difficulté d'abord).
    var tri = lire(cleTri, "").split(":"), col = tri[0], sens = tri[1] === "asc" ? 1 : -1;
    var corps = table.tBodies[0], lignes = Array.prototype.slice.call(corps.rows);
    lignes.sort(function (a, b) {
      if (col === "nom" || col === "site" || col === "type") {
        var ta = a.getAttribute("data-" + col), tb = b.getAttribute("data-" + col);
        if (ta !== tb) { return sens * ta.localeCompare(tb); }
        return a.getAttribute("data-nom").localeCompare(b.getAttribute("data-nom"));
      }
      if (col) {
        var x = parseFloat(a.getAttribute("data-" + col)), y = parseFloat(b.getAttribute("data-" + col));
        if (x !== y) { return sens * (x - y); }
      }
      return parseInt(a.getAttribute("data-rang"), 10) - parseInt(b.getAttribute("data-rang"), 10);
    });
    lignes.forEach(function (l) { corps.appendChild(l); });
    table.querySelectorAll("th[data-tri]").forEach(function (th) {
      if (th.getAttribute("data-tri") === col) { th.setAttribute("aria-sort", sens === 1 ? "ascending" : "descending"); }
      else { th.removeAttribute("aria-sort"); }
    });
    miradorMenuTri(table, col ? col + ":" + (sens === 1 ? "asc" : "desc") : "", function (v) { ecrire(cleTri, v); appliquer(); });
    // Filtre : tous les mots tapés doivent se trouver dans nom, site, type ou groupe.
    var champ = zone.querySelector("[data-filtre-parc]");
    if (champ && champ.value !== filtre && document.activeElement !== champ) { champ.value = filtre; }
    var mots = filtre.toLowerCase().split(/\s+/).filter(Boolean), visibles = 0;
    // Filtre d'état : « probleme » (gravité ≥ 1), une gravité précise, ou
    // les machines qui ont des éléments à valider.
    var etat = lire(cleEtat, ""), choixEtat = zone.querySelector("[data-filtre-etat]");
    if (choixEtat && choixEtat.value !== etat) { choixEtat.value = etat; }
    function etatGarde(l) {
      var g = l.getAttribute("data-etat");
      if (etat === "") { return true; }
      if (etat === "probleme") { return parseInt(g, 10) >= 1; }
      if (etat === "valider") { return parseInt(l.getAttribute("data-valider"), 10) > 0; }
      if (etat === "majs") { return parseInt(l.getAttribute("data-majs"), 10) > 0; }
      return g === etat;
    }
    lignes.forEach(function (l) {
      var texte = l.getAttribute("data-texte").toLowerCase();
      var garde = etatGarde(l) && mots.every(function (m) { return texte.indexOf(m) >= 0; });
      l.hidden = !garde;
      if (garde) { visibles++; }
    });
    var vide = zone.querySelector("[data-parc-vide]");
    if (vide) { vide.hidden = visibles > 0; }
    chaleur(lignes, etat !== "" || mots.length > 0);
    // Colonnes masquées.
    // Sans choix enregistré : colonnes cachées d'office par la page
    // (Site et Type quand le parc n'a qu'un site ou qu'un type).
    var masquees = lire(cleCol, table.getAttribute("data-colonnes-cachees") || "").split(",").filter(Boolean);
    zone.querySelectorAll("[data-colonne]").forEach(function (c) {
      var nom = c.getAttribute("data-colonne"), masquee = masquees.indexOf(nom) >= 0;
      c.checked = !masquee;
      table.classList.toggle("sans-" + nom, masquee);
    });
  }
  // Carte « Le parc sur 24 h » (SPEC § 37) : suit le filtre du tableau ;
  // les 10 plus chargées d'abord, le reste derrière « Voir les N autres ».
  var chaleurOuverte = {};
  function chaleur(lignesParc, filtrePose) {
    var cache = {};
    lignesParc.forEach(function (l) { cache[l.getAttribute("data-nom")] = l.hidden; });
    var total = 0;
    document.querySelectorAll("[data-chaleur]").forEach(function (bloc, n) {
      var gardees = 0, montrees = 0;
      bloc.querySelectorAll("tr[data-nom]").forEach(function (tr) {
        var nom = tr.getAttribute("data-nom");
        // Machine absente du tableau du parc : montrée seulement sans filtre.
        var garde = nom in cache ? !cache[nom] : !filtrePose;
        if (garde) { gardees++; }
        var montre = garde && (chaleurOuverte[n] || gardees <= 10);
        tr.hidden = !montre;
        if (montre) { montrees++; }
      });
      total += gardees;
      var b = bloc.querySelector("[data-chaleur-plus]");
      if (b) {
        b.hidden = gardees <= 10;
        b.textContent = chaleurOuverte[n] ? T("Voir seulement les 10 plus chargées") : mettre(T("Voir les %d autres"), gardees - montrees);
        b.setAttribute("data-n", n);
      }
    });
    var vide = document.querySelector("[data-chaleur-vide]");
    if (vide) { vide.hidden = total > 0 || !document.querySelector("[data-chaleur]"); }
  }
  document.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-chaleur-plus]");
    if (!b) { return; }
    var n = b.getAttribute("data-n");
    chaleurOuverte[n] = !chaleurOuverte[n];
    appliquer();
  });
  document.addEventListener("click", function (e) {
    var b = e.target.closest("th[data-tri] button");
    if (!b) { return; }
    var col = b.parentNode.getAttribute("data-tri"), tri = lire(cleTri, "").split(":");
    // 1er clic : du plus grand au plus petit (noms : A → Z) ; 2e : l'inverse ; 3e : ordre du serveur.
    var texte = col === "nom" || col === "site" || col === "type";
    var premier = texte ? "asc" : "desc", second = texte ? "desc" : "asc";
    var suivant = tri[0] !== col ? col + ":" + premier : (tri[1] === premier ? col + ":" + second : "");
    ecrire(cleTri, suivant);
    appliquer();
  });
  document.addEventListener("input", function (e) {
    if (e.target.matches && e.target.matches("[data-filtre-parc]")) { filtre = e.target.value; appliquer(); }
  });
  document.addEventListener("change", function (e) {
    if (e.target.matches && e.target.matches("[data-filtre-etat]")) { ecrire(cleEtat, e.target.value); appliquer(); return; }
    if (!e.target.matches || !e.target.matches("[data-colonne]")) { return; }
    var masquees = [];
    document.querySelectorAll("[data-colonne]").forEach(function (c) { if (!c.checked) { masquees.push(c.getAttribute("data-colonne")); } });
    ecrire(cleCol, masquees.join(","));
    appliquer();
  });
  document.addEventListener("mirador:fragment", appliquer);
  appliquer();
})();

// Recherche rapide (Ctrl+K ou bouton « Aller à… », SPEC § 58) : machines,
// conteneurs, sondes, services, tableaux, pages et actions. La liste est lue
// une fois (/data/goto) ; le filtrage se fait ici. Champ vide : favoris
// (☆ pour en ajouter) et pages récentes, retenus par ce navigateur. Tout est
// inséré comme TEXTE. Flèches et Entrée pour choisir.
(function () {
  var boite = null, champ = null, liste = null, tout = null, choix = 0;
  var cleRecents = "mirador-recents", cleFavoris = "mirador-favoris";
  function lire(cle) {
    try { var v = JSON.parse(window.localStorage.getItem(cle) || "[]"); return Array.isArray(v) ? v : []; } catch (e) { return []; }
  }
  function ecrire(cle, v) { try { window.localStorage.setItem(cle, JSON.stringify(v)); } catch (e) { /* stockage refusé */ } }
  function interne(l) { return typeof l === "string" && l.charAt(0) === "/" && l.charAt(1) !== "/"; }
  // genre : nom affiché du genre d'une ligne (le serveur et ce navigateur
  // gardent le mot français, qui sert aussi aux filtres « Page », « Action »).
  function genre(g) {
    // « Tableau » ici = tableau de bord ; ailleurs, la vue en tableau des
    // machines (« Table ») : une clé à part pour l'anglais.
    var noms = { "Récent": T("Récent"), "Page": T("Page"), "Action": T("Action"), "Machine": T("Machine"),
      "Tableau": (window.MIRADOR_EN && window.MIRADOR_EN["Tableau (type de destination)"]) || "Tableau", "Sonde": T("Sonde"), "Application": T("Application"), "Conteneur": T("Conteneur"),
      "Règle": T("Règle"), "Réglage": T("Réglage") };
    return noms[g] || g;
  }
  // Page récente : notée à chaque ouverture (8 au plus, sans doublon).
  // Clé = chemin et paramètres utiles, sans la période ni le zoom (« periode »,
  // « de », « a ») : une fiche vue en 1 h puis en 7 j reste une seule ligne.
  // Accueil et Conteneurs : sans « vue » (ni « ruche ») non plus, la vue est
  // retenue par le compte (rouvrir un ancien lien la changerait).
  // Les pages « introuvable » (adresse fausse, machine supprimée) ne sont
  // pas notées (SPEC § 182, revue de l'interface du 10/12).
  (function () {
    if (document.querySelector("[data-page-introuvable]")) { return; }
    if (/^\/(login|first-admin|fragments|data)(\/|$)/.test(window.location.pathname)) { return; }
    // sansPeriode : « /machines/web?periode=7d#reseau » → « /machines/web ».
    function sansPeriode(l) {
      var i = l.indexOf("#");
      if (i >= 0) { l = l.slice(0, i); }
      i = l.indexOf("?");
      if (i < 0) { return l; }
      var q = new URLSearchParams(l.slice(i + 1));
      var chemin = l.slice(0, i), enlever = ["periode", "de", "a"];
      if (chemin === "/" || chemin === "/containers") { enlever.push("vue", "ruche"); }
      enlever.forEach(function (k) { q.delete(k); });
      var reste = q.toString();
      return chemin + (reste ? "?" + reste : "");
    }
    var titre = document.title.replace(/ — mirador$/, ""), lien = sansPeriode(window.location.pathname + window.location.search), vus = {};
    vus[lien] = true;
    // Anciennes lignes (notées avec leur période) ramenées à la même clé :
    // les doublons disparaissent.
    var r = lire(cleRecents).filter(function (x) {
      if (!x || !interne(x.lien)) { return false; }
      x.lien = sansPeriode(x.lien);
      if (vus[x.lien]) { return false; }
      vus[x.lien] = true;
      return true;
    });
    r.unshift({ titre: titre, lien: lien, genre: "Récent" });
    ecrire(cleRecents, r.slice(0, 8));
  })();
  function construire() {
    boite = document.createElement("dialog");
    boite.className = "aller-boite";
    champ = document.createElement("input");
    champ.type = "search";
    champ.placeholder = T("Machine, conteneur, sonde, service, tableau, page…");
    champ.setAttribute("aria-label", T("Aller à"));
    champ.maxLength = 63;
    liste = document.createElement("ul");
    boite.appendChild(champ);
    boite.appendChild(liste);
    document.body.appendChild(boite);
    champ.addEventListener("input", function () { choix = 0; afficher(); });
    champ.addEventListener("keydown", function (e) {
      var liens = liste.querySelectorAll("a.aller-lien"), n = liens.length;
      if (e.key === "ArrowDown" && n) { choix = (choix + 1) % n; marquer(); e.preventDefault(); }
      if (e.key === "ArrowUp" && n) { choix = (choix + n - 1) % n; marquer(); e.preventDefault(); }
      if (e.key === "Enter" && liens[choix]) { window.location = liens[choix].getAttribute("href"); }
    });
    boite.addEventListener("click", function (e) { if (e.target === boite) { boite.close(); } });
  }
  function marquer() {
    var liens = liste.querySelectorAll("a.aller-lien");
    Array.prototype.forEach.call(liens, function (a, i) { a.parentNode.classList.toggle("choisi", i === choix); });
    if (liens[choix]) { liens[choix].scrollIntoView({ block: "nearest" }); }
  }
  function estFavori(lien) { return lire(cleFavoris).some(function (f) { return f.lien === lien; }); }
  function basculerFavori(d) {
    var f = lire(cleFavoris);
    if (estFavori(d.lien)) { f = f.filter(function (x) { return x.lien !== d.lien; }); } else { f.push({ titre: d.titre, lien: d.lien, genre: d.genre }); }
    ecrire(cleFavoris, f.slice(-20));
    afficher();
    champ.focus();
  }
  function section(titre) {
    var li = document.createElement("li");
    li.className = "aller-section";
    li.textContent = titre;
    liste.appendChild(li);
  }
  function ligne(d) {
    var li = document.createElement("li"), a = document.createElement("a"), g = document.createElement("span"), etoile = document.createElement("button");
    a.className = "aller-lien";
    a.setAttribute("href", d.lien);
    a.textContent = d.titre;
    g.textContent = genre(d.genre);
    a.appendChild(g);
    etoile.type = "button";
    etoile.className = "aller-favori";
    var fav = estFavori(d.lien);
    etoile.textContent = fav ? "★" : "☆";
    etoile.title = fav ? T("Retirer des favoris") : T("Ajouter aux favoris");
    etoile.setAttribute("aria-label", etoile.title);
    etoile.addEventListener("click", function (e) { e.preventDefault(); basculerFavori(d); });
    li.appendChild(a);
    li.appendChild(etoile);
    liste.appendChild(li);
  }
  function afficher() {
    var mots = champ.value.toLowerCase().split(/\s+/).filter(Boolean);
    liste.textContent = "";
    if (!mots.length) {
      var fav = lire(cleFavoris).filter(function (x) { return x && interne(x.lien); });
      var rec = lire(cleRecents).filter(function (x) { return x && interne(x.lien) && !estFavori(x.lien); }).slice(0, 5);
      if (fav.length) { section(T("Favoris")); fav.forEach(ligne); }
      if (rec.length) { section(T("Récents")); rec.forEach(ligne); }
      if (tout) { section(T("Pages")); tout.filter(function (d) { return d.genre === "Page"; }).slice(0, 6).forEach(ligne); }
    } else {
      var trouves = (tout || []).filter(function (d) {
        var t = (d.titre + " " + d.genre + " " + genre(d.genre)).toLowerCase();
        return mots.every(function (m) { return t.indexOf(m) >= 0; });
      });
      var actions = trouves.filter(function (d) { return d.genre === "Action"; });
      trouves.filter(function (d) { return d.genre !== "Action"; }).slice(0, 12).forEach(ligne);
      if (actions.length) { section(T("Actions")); actions.slice(0, 4).forEach(ligne); }
    }
    if (!liste.querySelector("a.aller-lien")) {
      var vide = document.createElement("li");
      vide.className = "vide";
      vide.textContent = tout ? T("Rien ne correspond.") : T("Chargement…");
      liste.appendChild(vide);
    }
    marquer();
  }
  function ouvrir() {
    if (!window.HTMLDialogElement) { return; }
    if (!boite) { construire(); }
    if (boite.open) { return; }
    champ.value = "";
    choix = 0;
    boite.showModal();
    afficher();
    if (tout) { return; }
    fetch("/data/goto", { headers: { "X-Requested-With": "mirador" }, credentials: "same-origin" })
      .then(function (r) { return r.ok ? r.json() : []; })
      .then(function (d) {
        // Liens internes seulement (jamais une adresse complète).
        tout = (d || []).filter(function (x) { return interne(x.lien); });
        afficher();
      })
      .catch(function () { tout = []; afficher(); });
  }
  document.addEventListener("keydown", function (e) {
    if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && (e.key === "k" || e.key === "K")) { e.preventDefault(); ouvrir(); }
  });
  document.addEventListener("click", function (e) {
    if (e.target.closest && e.target.closest("[data-aller]")) { ouvrir(); }
  });
})();

// Raccourcis clavier (SPEC § 182, revue de l'interface, A9) :
//   « ⌘ K » affiché sur Mac (Ctrl+K y marche aussi) ;
//   « / » : aller au premier champ de filtre visible de la page ;
//   « ? » : liste des raccourcis.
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

// Tableaux « Alertes en cours » (vue d'ensemble, fiche machine, Alertes) :
// tri par colonne (clic sur le titre) et filtres gravité + texte, retenus
// dans le navigateur. Sans JavaScript, le tableau reste dans l'ordre du
// serveur.
(function () {
  var cleTri = "mirador.alertes.tri", cleGravite = "mirador.alertes.gravite";
  function lire(cle, defaut) {
    try { var v = window.localStorage.getItem(cle); return v === null ? defaut : v; } catch (e) { return defaut; }
  }
  function ecrire(cle, v) { try { window.localStorage.setItem(cle, v); } catch (e) { /* rien */ } }
  var textes = {};
  function appliquer(zone, n) {
    var table = zone.querySelector("table");
    if (!table) { return; }
    table.querySelectorAll("th[data-tri]").forEach(function (th) {
      if (th.querySelector("button")) { return; }
      var b = document.createElement("button");
      b.type = "button";
      b.textContent = th.textContent;
      th.textContent = "";
      th.appendChild(b);
    });
    var tri = lire(cleTri, "").split(":"), col = tri[0], sens = tri[1] === "asc" ? 1 : -1;
    var corps = table.tBodies[0], lignes = Array.prototype.slice.call(corps.rows);
    lignes.sort(function (a, b) {
      if (col === "regle" || col === "machine") {
        var c = a.getAttribute("data-" + col).localeCompare(b.getAttribute("data-" + col));
        if (c !== 0) { return sens * c; }
      } else if (col) {
        var x = parseFloat(a.getAttribute("data-" + col)), y = parseFloat(b.getAttribute("data-" + col));
        if (x !== y) { return sens * (x - y); }
      }
      return parseInt(a.getAttribute("data-rang"), 10) - parseInt(b.getAttribute("data-rang"), 10);
    });
    lignes.forEach(function (l) { corps.appendChild(l); });
    table.querySelectorAll("th[data-tri]").forEach(function (th) {
      if (th.getAttribute("data-tri") === col) { th.setAttribute("aria-sort", sens === 1 ? "ascending" : "descending"); }
      else { th.removeAttribute("aria-sort"); }
    });
    miradorMenuTri(table, col ? col + ":" + (sens === 1 ? "asc" : "desc") : "", function (v) { ecrire(cleTri, v); tout(); });
    var gravite = lire(cleGravite, ""), choix = zone.querySelector("[data-filtre-gravite]");
    if (choix && choix.value !== gravite) { choix.value = gravite; }
    // Champ « Filtre » remis après un rechargement du bloc (il revient vide
    // du serveur alors que le filtre s'applique encore), sauf pendant la
    // saisie : SPEC § 182 (revue de l'interface du 10/12), comme le parc.
    var champ = zone.querySelector("[data-filtre-alertes]");
    if (champ && champ.value !== (textes[n] || "") && document.activeElement !== champ) { champ.value = textes[n] || ""; }
    var mots = (textes[n] || "").toLowerCase().split(/\s+/).filter(Boolean), visibles = 0;
    lignes.forEach(function (l) {
      var texte = l.getAttribute("data-texte").toLowerCase();
      var garde = (gravite === "" || l.getAttribute("data-gravite") === gravite) &&
        mots.every(function (m) { return texte.indexOf(m) >= 0; });
      l.hidden = !garde;
      if (garde) { visibles++; }
    });
    var vide = zone.querySelector("[data-alertes-vide]");
    if (vide) { vide.hidden = visibles > 0; }
  }
  function tout() {
    document.querySelectorAll("[data-alertes]").forEach(function (z, n) { appliquer(z, n); });
  }
  tout();
  // Bloc rechargé en fond : tri et filtres remis (relecture du 21/11).
  document.addEventListener("mirador:fragment", tout);
  document.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-alertes] th[data-tri] button");
    if (!b) { return; }
    var col = b.parentNode.getAttribute("data-tri"), tri = lire(cleTri, "").split(":");
    // Premier clic : décroissant (la plus grave, la plus récente d'abord) ;
    // pour les noms : croissant. Troisième clic : ordre du serveur.
    var premier = (col === "regle" || col === "machine") ? "asc" : "desc";
    var second = premier === "asc" ? "desc" : "asc", nouveau;
    if (tri[0] !== col) { nouveau = col + ":" + premier; }
    else if (tri[1] === premier) { nouveau = col + ":" + second; }
    else { nouveau = ""; }
    ecrire(cleTri, nouveau);
    tout();
  });
  document.addEventListener("change", function (e) {
    if (e.target.matches && e.target.matches("[data-alertes] [data-filtre-gravite]")) {
      ecrire(cleGravite, e.target.value);
      tout();
    }
  });
  document.addEventListener("input", function (e) {
    if (e.target.matches && e.target.matches("[data-alertes] [data-filtre-alertes]")) {
      var zones = document.querySelectorAll("[data-alertes]");
      for (var n = 0; n < zones.length; n++) {
        if (zones[n].contains(e.target)) { textes[n] = e.target.value; appliquer(zones[n], n); }
      }
    }
  });
})();

// Tous les autres tableaux (demande du 12/11) : tri par clic sur un titre et,
// à partir de 6 lignes, un champ « Filtrer ce tableau ». Le tri comprend les
// nombres (« 1 234,5 »), les tailles (« 20,5 Go »), les durées (« il y a
// 3 min », « 2 h 05 ») et les dates (« 12/11/2026 08:14 »). Le tri choisi est
// retenu par page. Exclus : tableaux déjà triables (vue d'ensemble, alertes),
// tableaux d'édition (class « formulaire », l'ordre y compte), tableaux
// marqués data-sans-tri, lignes fusionnées (colspan).
(function () {
  var unites = { o: 1, ko: 1e3, mo: 1e6, go: 1e9, to: 1e12, kio: 1024, mio: 1048576, gio: 1073741824, tio: 1099511627776,
    ms: 0.001, s: 1, min: 60, h: 3600, j: 86400,
    // Interface en anglais (SPEC § 159) : « 20.5 GB », « 2 d ».
    b: 1, kb: 1e3, mb: 1e6, gb: 1e9, tb: 1e12, kib: 1024, mib: 1048576, gib: 1073741824, tib: 1099511627776, d: 86400 };
  // En anglais : virgule des milliers (« 38,214 »), point décimal.
  var EN = document.documentElement.lang === "en";
  var reNombre = EN ? /^(-?\d[\d,]*(?:\.\d+)?)\s*(%|[kKmMgGtT]?i?B|ms|s|min|h|d)?(?:\s|$|\/)/
    : /^(-?\d[\d ]*(?:[.,]\d+)?)\s*(%|[kKmMgGtT]?i?o|ms|s|min|h|j)?(?:\s|$|\/)/;
  function valeur(td) {
    var brut = td.getAttribute("data-valeur");
    if (brut !== null) { var n = parseFloat(brut); return isNaN(n) ? brut.toLowerCase() : n; }
    var t = td.textContent.replace(/[  ]/g, " ").trim();
    if (t === "" || t === "—" || t === "-") { return null; }
    var d = t.match(/^(\d{2})\/(\d{2})\/(\d{4})(?:\s+(\d{2}):(\d{2})(?::(\d{2}))?)?/);
    if (d) { return Date.UTC(+d[3], +d[2] - 1, +d[1], +(d[4] || 0), +(d[5] || 0), +(d[6] || 0)); }
    var r = t.match(/^il y a\s+(\d+)\s*(s|min|h|j)\b/i);
    if (r) { return parseInt(r[1], 10) * unites[r[2].toLowerCase()]; }
    // Durées des règles : « 3d », « 15m », « 1h30m », « 0s ».
    if (/^(\d+(d|h|m|s))+$/.test(t)) {
      var total = 0, mult = { d: 86400, h: 3600, m: 60, s: 1 };
      t.replace(/(\d+)(d|h|m|s)/g, function (_, n, u) { total += parseInt(n, 10) * mult[u]; return ""; });
      return total;
    }
    var hm = t.match(/^(\d+)\s*h\s*(\d{2})$/);
    if (hm) { return parseInt(hm[1], 10) * 3600 + parseInt(hm[2], 10) * 60; }
    var m = t.match(reNombre);
    if (m) {
      var x = parseFloat(EN ? m[1].replace(/,/g, "") : m[1].replace(/ /g, "").replace(",", "."));
      if (!isNaN(x)) { return x * (m[2] && unites[m[2].toLowerCase()] ? unites[m[2].toLowerCase()] : 1); }
    }
    return t.toLowerCase();
  }
  function comparer(a, b) {
    if (a === null && b === null) { return 0; }
    if (a === null) { return 1; }
    if (b === null) { return -1; }
    if (typeof a === "number" && typeof b === "number") { return a - b; }
    return String(a).localeCompare(String(b), "fr", { numeric: true, sensitivity: "base" });
  }
  function lire(cle) { try { return window.localStorage.getItem(cle) || ""; } catch (e) { return ""; } }
  function ecrire(cle, v) { try { window.localStorage.setItem(cle, v); } catch (e) { /* rien */ } }
  function exclu(table) {
    return table.hasAttribute("data-sans-tri") || table.classList.contains("formulaire") || table.classList.contains("parc") ||
      table.closest("[data-alertes], [data-parc]") || table.querySelector("th[data-tri]") ||
      !table.tHead || !table.tBodies[0] || table.tBodies[0].rows.length < 2 || table.tBodies[0].querySelector("td[colspan], th[colspan]");
  }
  function trier(table, cle) {
    var etat = lire(cle).split(":"), col = etat[0] === "" ? -1 : parseInt(etat[0], 10), sens = etat[1] === "desc" ? -1 : 1;
    var corps = table.tBodies[0], lignes = Array.prototype.slice.call(corps.rows);
    lignes.sort(function (a, b) {
      if (col >= 0 && a.cells[col] && b.cells[col]) {
        var c = comparer(valeur(a.cells[col]), valeur(b.cells[col]));
        if (c !== 0) { return sens * c; }
      }
      return parseInt(a.getAttribute("data-rang-tri"), 10) - parseInt(b.getAttribute("data-rang-tri"), 10);
    });
    lignes.forEach(function (l) { corps.appendChild(l); });
    var ths = table.tHead.rows[0].cells;
    for (var i = 0; i < ths.length; i++) {
      if (i === col) { ths[i].setAttribute("aria-sort", sens === 1 ? "ascending" : "descending"); }
      else { ths[i].removeAttribute("aria-sort"); }
    }
    if (table._menuTri) { table._menuTri.value = col >= 0 ? col + ":" + (sens === 1 ? "asc" : "desc") : ""; }
  }
  // menuTri : sur téléphone, le tableau passe en cartes et ses titres de
  // colonnes sont cachés : un menu « Trier » les remplace (retour du 20/11,
  // « il faut du tri dans les sondes »). Caché sur ordinateur (CSS).
  function menuTri(table, cle, cols) {
    if (cols.length === 0) { return; }
    var lab = document.createElement("label");
    lab.className = "tri-cartes";
    lab.appendChild(document.createTextNode(T("Trier") + " "));
    var sel = document.createElement("select");
    var o = document.createElement("option");
    o.value = ""; o.textContent = T("ordre de la page");
    sel.appendChild(o);
    cols.forEach(function (c) {
      [["asc", " ↑"], ["desc", " ↓"]].forEach(function (s) {
        var x = document.createElement("option");
        x.value = c.i + ":" + s[0]; x.textContent = c.nom + s[1];
        sel.appendChild(x);
      });
    });
    sel.addEventListener("change", function () { ecrire(cle, sel.value); trier(table, cle); });
    lab.appendChild(sel);
    var avant = table.closest(".defile") || table;
    avant.parentNode.insertBefore(lab, avant);
    table._menuTri = sel;
  }
  // nomTableau : nom stable d'un tableau dans sa page, pour retenir son tri.
  // Avant : son numéro dans la page, qui change quand un bloc apparaît ou
  // disparaît (le tri retenu passait à un autre tableau). Maintenant : l'id
  // du tableau ou de sa section, sinon le titre h2 / h3 de son bloc ; le
  // rang dans le bloc départage plusieurs tableaux ; repli : le numéro.
  // SPEC § 182 (revue de l'interface du 10/12).
  function nomTableau(table, n) {
    if (table.id) { return "#" + table.id; }
    var bloc = table.closest("section, details, .carte, article");
    if (!bloc) { return String(n); }
    var nom = "";
    var avecId = table.closest("section[id], details[id], .carte[id], article[id]");
    if (avecId) { bloc = avecId; nom = "#" + avecId.id; }
    else {
      var titre = bloc.querySelector("h2, h3") || bloc.querySelector("summary strong, summary");
      nom = titre ? titre.textContent.replace(/\s+/g, " ").replace(/\(\d+\)|\d+/g, "").trim().slice(0, 60) : "";
    }
    if (!nom) { return String(n); }
    var rang = Array.prototype.indexOf.call(bloc.querySelectorAll("table"), table);
    return nom + (rang > 0 ? "." + rang : "");
  }
  function preparer(table, n) {
    if (table.getAttribute("data-trie") || exclu(table)) { return; }
    table.setAttribute("data-trie", "1");
    var cle = "mirador.tri." + location.pathname + "." + nomTableau(table, n);
    Array.prototype.forEach.call(table.tBodies[0].rows, function (l, i) { l.setAttribute("data-rang-tri", i); });
    var ths = table.tHead.rows[0].cells, cols = [];
    Array.prototype.forEach.call(ths, function (th, i) {
      if (th.textContent.trim() === "" || th.querySelector("button, input, select, a")) { return; }
      cols.push({ i: i, nom: th.textContent.trim() });
      th.setAttribute("data-tri", String(i)); // même style que les autres titres triables
      var b = document.createElement("button");
      b.type = "button";
      b.textContent = th.textContent.trim();
      th.textContent = "";
      th.appendChild(b);
      b.addEventListener("click", function () {
        // 1er clic : croissant ; 2e : décroissant ; 3e : ordre d'origine.
        var etat = lire(cle).split(":"), nouveau;
        if (etat[0] !== String(i)) { nouveau = i + ":asc"; }
        else if (etat[1] === "asc") { nouveau = i + ":desc"; }
        else { nouveau = ""; }
        ecrire(cle, nouveau);
        trier(table, cle);
      });
    });
    if (table.tBodies[0].rows.length >= 6 && !table.hasAttribute("data-sans-filtre")) {
      var champ = document.createElement("input");
      champ.type = "search";
      champ.placeholder = T("Filtrer ce tableau…");
      champ.setAttribute("aria-label", T("Filtrer ce tableau"));
      champ.maxLength = 63;
      champ.className = "filtre-tableau";
      var avant = table.closest(".defile") || table;
      avant.parentNode.insertBefore(champ, avant);
      champ.addEventListener("input", function () {
        var mots = champ.value.toLowerCase().split(/\s+/).filter(Boolean);
        Array.prototype.forEach.call(table.tBodies[0].rows, function (l) {
          var texte = l.textContent.toLowerCase();
          l.hidden = !mots.every(function (m) { return texte.indexOf(m) >= 0; });
        });
      });
    }
    if ((table.hasAttribute("data-cartes") || table.closest(".defile")) && table.tBodies[0].rows.length >= 3 && !table.hasAttribute("data-sans-menu-tri")) { menuTri(table, cle, cols); }
    if (lire(cle)) { trier(table, cle); }
  }
  function tout() {
    var tables = document.querySelectorAll("table");
    var vues = [];
    Array.prototype.forEach.call(tables, function (t) {
      if (vues.indexOf(t) >= 0) { return; }
      vues.push(t);
      preparer(t, vues.length - 1);
    });
  }
  tout();
  document.addEventListener("mirador:fragment", tout);
})();

// --- Thème par utilisateur (SPEC § 25) ------------------------------------------
// Sélecteur Jour / Nuit / Auto en bas du menu : le thème change tout de
// suite, puis le choix est enregistré dans le compte (sans recharger).
// Menu replié : seul le choix actif est montré, un clic passe au suivant.
(function () {
  "use strict";
  var form = document.querySelector("[data-themes]");
  if (!form) { return; }
  var ordre = ["clair", "sombre", "auto"];
  var boutons = form.querySelectorAll("button[name=theme]");
  function appliquer(theme) {
    if (theme === "auto") { document.documentElement.removeAttribute("data-theme"); }
    else { document.documentElement.setAttribute("data-theme", theme); }
    boutons.forEach(function (b) { b.setAttribute("aria-checked", b.value === theme ? "true" : "false"); });
    document.dispatchEvent(new CustomEvent("mirador:theme", { detail: theme }));
  }
  form.addEventListener("click", function (e) {
    var b = e.target.closest("button[name=theme]");
    if (!b) { return; }
    e.preventDefault();
    var theme = b.value;
    var appli = document.getElementById("appli");
    if (appli && appli.classList.contains("replie") && b.getAttribute("aria-checked") === "true") {
      theme = ordre[(ordre.indexOf(theme) + 1) % ordre.length];
    }
    appliquer(theme);
    fetch(form.getAttribute("action"), { method: "POST", credentials: "same-origin",
      headers: { "X-Requested-With": "mirador", "X-CSRF": document.body.getAttribute("data-csrf") || "" },
      body: new URLSearchParams({ theme: theme }) }).catch(function () { /* gardé pour cette page */ });
  });
})();

// Réglages du certificat : seuls les champs du fournisseur DNS choisi sont
// montrés et envoyés (les autres sont désactivés).
document.addEventListener("change", function (e) {
  var choix = e.target.closest("[data-choix-fournisseur]");
  if (!choix) { return; }
  choix.form.querySelectorAll("[data-fournisseur]").forEach(function (f) {
    var actif = f.getAttribute("data-fournisseur") === choix.value;
    f.hidden = !actif;
    f.disabled = !actif;
  });
});

// --- Aides affichées / masquées (SPEC § 26) ---------------------------------------
// Bouton « Avec aides / Sans aides » en bas du menu : la page change tout de
// suite, puis le choix est enregistré dans le compte (sans recharger).
// Menu replié : seul le choix actif est montré, un clic passe à l'autre.
(function () {
  "use strict";
  var form = document.querySelector("[data-aides]");
  if (!form) { return; }
  var boutons = form.querySelectorAll("button[name=aides]");
  form.addEventListener("click", function (e) {
    var b = e.target.closest("button[name=aides]");
    if (!b) { return; }
    e.preventDefault();
    var choix = b.value;
    var appli = document.getElementById("appli");
    if (appli && appli.classList.contains("replie") && b.getAttribute("aria-checked") === "true") {
      choix = choix === "avec" ? "sans" : "avec";
    }
    document.body.classList.toggle("sans-aides", choix === "sans");
    boutons.forEach(function (x) { x.setAttribute("aria-checked", x.value === choix ? "true" : "false"); });
    fetch(form.getAttribute("action"), { method: "POST", credentials: "same-origin",
      headers: { "X-Requested-With": "mirador", "X-CSRF": document.body.getAttribute("data-csrf") || "" },
      body: new URLSearchParams({ aides: choix }) }).catch(function () { /* gardé pour cette page */ });
  });
})();

// --- Alertes (SPEC § 28) ------------------------------------------------------
// « Nouvelles depuis votre dernière visite » (heure de la visite précédente
// gardée dans ce navigateur), nombre d'alertes dans le titre de l'onglet,
// refait après chaque rechargement du bloc ; menu « Silence » refermé au
// clic ailleurs.
(function () {
  "use strict";
  // « body [data-nb-alertes] » : le <body> porte aussi cet attribut
  // (relecture du 21/11 : l'heure de visite était notée sur toutes les pages).
  if (!document.querySelector("body [data-nb-alertes]")) { return; }
  var CLE = "mirador.alertes.vu", vu = 0, titre = document.title.replace(/^\(\d+\) /, "");
  try { vu = parseInt(window.localStorage.getItem(CLE) || "0", 10) || 0; } catch (e) { vu = 0; }
  function marquer() {
    var z = document.querySelector("body [data-nb-alertes]");
    if (!z) { return; }
    var n = 0;
    z.querySelectorAll("tr[data-depuis]").forEach(function (tr) {
      var nouvelle = vu > 0 && parseInt(tr.getAttribute("data-depuis"), 10) > vu;
      tr.classList.toggle("nouvelle", nouvelle);
      if (nouvelle) { n++; }
    });
    var c = z.querySelector("[data-nb-nouvelles]");
    if (c) { c.textContent = String(n); }
    var t = parseInt(z.getAttribute("data-nb-alertes") || "0", 10);
    document.title = (t > 0 ? "(" + t + ") " : "") + titre;
  }
  marquer();
  document.addEventListener("mirador:fragment", marquer);
  function noter() { try { window.localStorage.setItem(CLE, String(Date.now())); } catch (e) { /* navigateur sans stockage */ } }
  window.addEventListener("pagehide", noter);
  document.addEventListener("visibilitychange", function () { if (document.hidden) { noter(); } });
  document.addEventListener("click", function (e) {
    document.querySelectorAll("details.menu-silence[open]").forEach(function (d) {
      if (!d.contains(e.target)) { d.removeAttribute("open"); }
    });
  });
})();

// --- Page d'une machine (SPEC § 29) -------------------------------------------
// Sections de graphiques repliées : retenues dans ce navigateur
// (data-memoire-replie = nom de la page).
(function () {
  "use strict";
  var zone = document.querySelector("[data-memoire-replie]");
  if (!zone) { return; }
  var cle = "mirador.replie." + zone.getAttribute("data-memoire-replie");
  var replies = {};
  var jamaisRegle = false;
  try {
    var brut = window.localStorage.getItem(cle);
    jamaisRegle = brut === null;
    replies = JSON.parse(brut || "{}") || {};
  } catch (e) { replies = {}; }
  // Téléphone, première visite : seule la première section est ouverte
  // (page courte, courbes des autres sections pas chargées). Ensuite, ce
  // que l'on ouvre ou replie est retenu comme sur grand écran.
  var court = jamaisRegle && window.matchMedia && window.matchMedia("(max-width: 640px)").matches;
  zone.querySelectorAll("details.rangee").forEach(function (d, i) {
    if (replies[d.id] || (court && i > 0)) { d.removeAttribute("open"); }
    d.addEventListener("toggle", function () {
      if (d.open) { delete replies[d.id]; } else { replies[d.id] = 1; }
      try { window.localStorage.setItem(cle, JSON.stringify(replies)); } catch (e) { /* navigateur sans stockage */ }
    });
  });
})();

// Rechargement automatique (SPEC § 32) : [data-recharger="15"] tant qu'une
// étape avance (création d'un certificat, mise à jour du serveur), sauf si
// on est en train de remplir un champ.
// Retour du 21/11 : pendant la mise à jour du serveur, un rechargement
// complet tombait parfois pendant le redémarrage du conteneur et le
// navigateur restait sur sa page « serveur inaccessible ». Désormais la
// page est demandée en fond : si le serveur ne répond pas, on garde la page
// affichée avec un message et on réessaie ; s'il répond, seul le bloc qui
// avance est remplacé (rechargement complet seulement quand il a fini).
(function () {
  var el = document.querySelector("[data-recharger]");
  if (!el) { return; }
  var s = Math.max(5, parseInt(el.getAttribute("data-recharger"), 10) || 15);
  var coupeDepuis = 0; // heure de la première absence de réponse
  var note = null;
  function noter(texte) {
    if (!texte) { if (note) { note.remove(); note = null; } return; }
    if (!note) {
      note = document.createElement("p");
      note.className = "message attention";
      note.setAttribute("role", "status");
      el.parentNode.insertBefore(note, el);
    }
    note.textContent = texte;
  }
  function suivant() { setTimeout(essayer, s * 1000); }
  function absent() {
    if (!coupeDepuis) { coupeDepuis = Date.now(); }
    var sec = Math.round((Date.now() - coupeDepuis) / 1000);
    noter(mettre(T("Le serveur ne répond pas pour l'instant (redémarrage en cours ?) : nouvel essai toutes les %d s, la page se mettra à jour toute seule."), s) +
      (sec > 0 ? " " + mettre(T("Sans réponse depuis %d s."), sec) : ""));
    suivant();
  }
  function essayer() {
    var a = document.activeElement;
    if (document.hidden || (a && /^(INPUT|TEXTAREA|SELECT)$/.test(a.tagName))) { suivant(); return; }
    var ctl = window.AbortController ? new AbortController() : null;
    var minuterie = ctl ? setTimeout(function () { ctl.abort(); }, 8000) : 0;
    fetch(window.location.href, { cache: "no-store", credentials: "same-origin", signal: ctl ? ctl.signal : undefined })
      .then(function (r) {
        clearTimeout(minuterie);
        if (!r.ok) { absent(); return null; } // 502/503/504 du proxy pendant le redémarrage
        if (r.redirected) { window.location.href = r.url; return null; } // session perdue : connexion
        return r.text();
      })
      .then(function (html) {
        if (html === null || html === undefined) { return; }
        var doc = new DOMParser().parseFromString(html, "text/html");
        var neuf = doc.querySelector("[data-recharger]");
        if (!neuf) { window.location.reload(); return; } // terminé : page complète (serveur joignable)
        coupeDepuis = 0;
        noter("");
        var copie = document.importNode(neuf, true);
        el.replaceWith(copie);
        el = copie;
        // Bloc neuf : tableaux en cartes sur téléphone, tri… (retour du
        // 21/11 : la liste des sondes redevenait un tableau trop large).
        document.dispatchEvent(new Event("mirador:fragment"));
        suivant();
      })
      .catch(function () { clearTimeout(minuterie); absent(); });
  }
  suivant();
})();

// Page Logs (SPEC § 33) : détail d'une ligne au clic, copier, zoom sur
// l'histogramme, mode direct. Le contenu des logs est toujours posé avec
// textContent (jamais comme du HTML).
(function () {
  function basculer(tr) {
    var d = tr.nextElementSibling;
    if (!d || !d.classList.contains("logs-detail")) { return; }
    d.hidden = !d.hidden;
    tr.setAttribute("aria-expanded", d.hidden ? "false" : "true");
    tr.classList.toggle("ouvert", !d.hidden);
  }
  document.addEventListener("click", function (e) {
    var tr = e.target.closest && e.target.closest("[data-logs-ouvrir]");
    if (tr && !e.target.closest("a, button") && !(window.getSelection && String(window.getSelection()))) { basculer(tr); }
  });
  document.addEventListener("keydown", function (e) {
    var tr = e.target.closest && e.target.closest("[data-logs-ouvrir]");
    if (tr && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); basculer(tr); }
  });
  function copier(texte, bouton) {
    var fini = function () {
      var avant = bouton.textContent;
      bouton.textContent = T("Copié ✓");
      setTimeout(function () { bouton.textContent = avant; }, 1500);
    };
    if (navigator.clipboard && navigator.clipboard.writeText) { navigator.clipboard.writeText(texte).then(fini, function () {}); }
  }
  document.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-copier-ligne], [data-copier-json], [data-copier-lien]");
    if (!b) { return; }
    e.preventDefault();
    if (b.hasAttribute("data-copier-json")) { copier(b.getAttribute("data-copier-json"), b); return; }
    if (b.hasAttribute("data-copier-lien")) { copier(new URL(b.getAttribute("href"), window.location.href).href, b); return; }
    var tr = b.closest(".logs-detail").previousElementSibling;
    copier(Array.prototype.map.call(tr.cells, function (c) { return c.textContent.trim(); }).filter(Boolean).join(" "), b);
  });

  // Zoom : glisser sur l'histogramme choisit une période (de, a).
  var svg = document.querySelector("[data-zoom-logs]");
  if (svg) {
    var debut = parseInt(svg.getAttribute("data-debut"), 10), fin = parseInt(svg.getAttribute("data-fin"), 10);
    var sel = svg.querySelector(".h-selection"), x0 = null;
    var pos = function (e) {
      var r = svg.getBoundingClientRect();
      return Math.max(0, Math.min(1, (e.clientX - r.left) / r.width));
    };
    // Événements pointeur : souris et doigt (relecture du 21/11).
    svg.addEventListener("pointerdown", function (e) {
      x0 = pos(e); e.preventDefault();
      try { svg.setPointerCapture(e.pointerId); } catch (x) { /* ancien navigateur */ }
    });
    svg.addEventListener("pointercancel", function () { x0 = null; sel.setAttribute("width", "0"); });
    window.addEventListener("pointermove", function (e) {
      if (x0 === null) { return; }
      var x = pos(e);
      sel.setAttribute("x", String(Math.min(x0, x) * 1000));
      sel.setAttribute("width", String(Math.abs(x - x0) * 1000));
    });
    window.addEventListener("pointerup", function (e) {
      if (x0 === null) { return; }
      var x = pos(e), a = Math.min(x0, x), b = Math.max(x0, x);
      x0 = null;
      if (b - a < 0.01) { sel.setAttribute("width", "0"); return; }
      var q = new URLSearchParams(window.location.search);
      q.set("de", String(Math.round(debut + (fin - debut) * a)));
      q.set("a", String(Math.round(debut + (fin - debut) * b)));
      q.delete("avant");
      window.location = "/logs?" + q.toString();
    });
  }

  // Mode direct (SPEC § 99) : les nouvelles lignes arrivent en haut du
  // tableau dès que le serveur les reçoit (flux EventSource, 1 à 2 s) ;
  // sans EventSource, lues toutes les 5 s. Quand on lit plus bas dans la
  // page, qu'on survole le tableau ou qu'une ligne est ouverte, elles sont
  // gardées de côté : « ↑ N nouvelles lignes » les affiche.
  var bouton = document.querySelector("[data-logs-direct]");
  if (!bouton) { return; }
  var minuterie = null, flux = null, finDirect = 0, dernier = 0, nouvelles = 0, enAttente = [];
  var bandeau = document.querySelector("[data-logs-nouvelles]");
  document.querySelectorAll("[data-logs-ouvrir][data-t]").forEach(function (tr) { dernier = Math.max(dernier, parseInt(tr.getAttribute("data-t"), 10) || 0); });
  function enPause() {
    var t = document.querySelector("[data-logs-table]");
    var haut = t ? t.getBoundingClientRect().top + window.scrollY : 0;
    return document.hidden || (t && t.matches(":hover")) || !!document.querySelector(".logs-detail:not([hidden])") ||
      window.scrollY > haut + 200; // on lit plus bas : on ne fait pas bouger les lignes
  }
  function cellule(tr, texte, classe) {
    var td = document.createElement("td");
    if (classe) { td.className = classe; }
    td.textContent = texte;
    tr.appendChild(td);
    return td;
  }
  function majBandeau() {
    if (!bandeau) { return; }
    bandeau.hidden = !enAttente.length && !nouvelles;
    bandeau.textContent = enAttente.length ? "↑ " + mettre(T("%d nouvelle(s) ligne(s) : afficher"), enAttente.length) :
      mettre(T("%d nouvelle(s) ligne(s) depuis l'activation du mode direct"), nouvelles);
    bandeau.classList.toggle("attente", enAttente.length > 0);
  }
  function inserer(lignes) {
    var t = document.querySelector("[data-logs-table]");
    if (!t || !lignes.length) { return; }
    t.hidden = false;
    document.querySelectorAll("tr.logs-ligne-log.nouvelle").forEach(function (x) { x.classList.remove("toute-neuve"); });
    var corps = t.tBodies[0], avant = corps.querySelector("tr.logs-ligne-log");
    // Plus anciennes d'abord dans la boucle : la plus récente finit en haut.
    lignes.slice().reverse().forEach(function (l) {
      var tr = document.createElement("tr");
      tr.className = "logs-ligne-log nouvelle toute-neuve " + (l.classe || "");
      cellule(tr, l.heure, "mono logs-heure");
      // Machine en gras, origine dessous ; pastille seulement pour
      // avertissement et erreur (même forme que les lignes de la page).
      var qui = cellule(tr, "", "logs-qui"), b = document.createElement("b"), o = document.createElement("small");
      b.textContent = l.host || ""; o.textContent = l.origine || l.job || "";
      qui.appendChild(b); qui.appendChild(o);
      var niv = cellule(tr, "", "logs-niveau");
      var libelle = l.classe === "err" ? T("Erreur") : l.classe === "warn" ? T("Avert.") : "";
      if (libelle) { var s = document.createElement("span"); s.className = "logs-niv " + l.classe; s.textContent = libelle; s.title = mettre(T("Niveau : %s"), l.niveau || ""); niv.appendChild(s); }
      cellule(tr, l.msg, "logs-msg");
      corps.insertBefore(tr, avant);
      avant = tr;
    });
    nouvelles += lignes.length;
  }
  function recevoir(lignes) {
    lignes.forEach(function (l) { dernier = Math.max(dernier, l.t); });
    enAttente = enAttente.concat(lignes).slice(-2000); // borne mémoire
    vider();
  }
  function vider(force) {
    if (enAttente.length && (force || !enPause())) {
      inserer(enAttente);
      enAttente = [];
    }
    majBandeau();
  }
  if (bandeau) {
    bandeau.addEventListener("click", function () {
      var t = document.querySelector("[data-logs-table]");
      if (t) { window.scrollTo({ top: Math.max(0, t.getBoundingClientRect().top + window.scrollY - 120) }); }
      vider(true);
    });
  }
  window.addEventListener("scroll", function () { if (enAttente.length) { vider(); } }, { passive: true });
  function tirer() {
    if (Date.now() > finDirect) { arreter(); return; }
    if (document.hidden) { return; }
    fetch(bouton.getAttribute("data-logs-direct") + "&depuis=" + dernier, { headers: { "X-Requested-With": "mirador" }, credentials: "same-origin" })
      .then(function (r) { if (r.status === 401) { window.location = "/login"; return null; } return r.json(); })
      .then(function (d) { if (d && d.lignes) { recevoir(d.lignes); } })
      .catch(function () {});
  }
  function arreter() {
    clearInterval(minuterie);
    minuterie = null;
    if (flux) { flux.close(); flux = null; }
    bouton.classList.remove("actif");
    bouton.setAttribute("aria-pressed", "false");
    bouton.querySelector("span").textContent = T("Direct");
  }
  bouton.addEventListener("click", function () {
    if (minuterie || flux) { arreter(); return; }
    if (!dernier) { dernier = Date.now() - 60000; }
    finDirect = Date.now() + 30 * 60 * 1000; // arrêt seul après 30 min
    bouton.classList.add("actif");
    bouton.setAttribute("aria-pressed", "true");
    var url = bouton.getAttribute("data-logs-flux");
    if (window.EventSource && url) {
      bouton.querySelector("span").textContent = T("En direct");
      flux = new EventSource(url + "&depuis=" + dernier);
      flux.addEventListener("lignes", function (e) {
        try { recevoir(JSON.parse(e.data).lignes || []); } catch (x) { /* lot illisible : ignoré */ }
      });
      flux.addEventListener("fin", arreter);
      flux.onerror = function () {
        if (flux && flux.readyState === 2) {
          // Fermé par le serveur (refus : trop de pages en direct, session…).
          arreter();
          bouton.querySelector("span").textContent = T("Direct indisponible");
          bouton.title = T("Le serveur a refusé le direct (trop de pages ouvertes ?). Réessayer plus tard.");
          setTimeout(function () { if (!flux && !minuterie) { bouton.querySelector("span").textContent = T("Direct"); } }, 8000);
        }
      };
      return;
    }
    bouton.querySelector("span").textContent = T("En direct · 5 s");
    tirer();
    minuterie = setInterval(tirer, 5000);
  });
  // Onglet caché plus de 30 s : flux fermé (il occupe une des places du
  // serveur), repris au retour (relecture du 21/11).
  var cache = null, aReprendre = false;
  document.addEventListener("visibilitychange", function () {
    if (document.hidden) {
      if (flux) { cache = setTimeout(function () { if (flux && document.hidden) { arreter(); aReprendre = true; } }, 30000); }
      return;
    }
    clearTimeout(cache);
    if (aReprendre && Date.now() < finDirect) { aReprendre = false; bouton.click(); }
  });
})();

// Actions protégées (boutons data-code) : si le mode administration est
// fermé, le code 2FA est demandé dans une petite boîte au moment d'envoyer,
// sans perdre ce qui est saisi dans le formulaire. Le serveur vérifie tout ;
// sans JavaScript, il répond « code 2FA demandé » et le mode administration
// s'ouvre depuis « Mon compte ».
//  - data-code : toujours ;
//  - data-code-sauf="nom" : pas si la case de ce nom est cochée (essai) ;
//  - data-code-long="nom" : seulement si la durée du champ dépasse 24 h.
(function () {
  if (!window.HTMLDialogElement) { return; }
  var boite = null, champ = null, suite = null;
  // Durées du serveur : « 90m », « 2h », « 1d12h », « 1w »… en secondes
  // (NaN si le texte n'est pas une durée : le serveur tranchera).
  function secondes(texte) {
    var unites = { ms: 0.001, s: 1, m: 60, h: 3600, d: 86400, w: 604800, y: 31536000 };
    var re = /(\d+)(ms|s|m|h|d|w|y)/g, total = 0, lu = 0, m;
    texte = String(texte).trim();
    while ((m = re.exec(texte))) { total += parseInt(m[1], 10) * unites[m[2]]; lu += m[0].length; }
    return lu === texte.length && lu > 0 ? total : NaN;
  }
  function demander(apres) {
    if (!boite) {
      boite = document.createElement("dialog");
      boite.className = "code-boite";
      var f = document.createElement("form");
      f.method = "dialog";
      var titre = document.createElement("h2");
      titre.textContent = T("Action protégée");
      var texte = document.createElement("p");
      texte.textContent = T("Saisir le code 2FA. Il ouvre aussi le mode administration : plus de code pendant quelques minutes.");
      // Champ « nom d'utilisateur » sans nom : pour que le gestionnaire de
      // mots de passe propose le bon code (jamais envoyé au serveur).
      // Mêmes repères que la page de connexion (Bitwarden / Vaultwarden
      // cherchent « username » puis un champ « totp » / « one-time-code ») :
      // sans nom ni id, Bitwarden ne proposait pas le code ici (19/11).
      // Formulaire « dialog » : rien n'est envoyé au serveur par ce biais.
      var u = document.createElement("input");
      u.type = "text"; u.name = "username"; u.autocomplete = "username"; u.readOnly = true; u.hidden = true; u.tabIndex = -1;
      u.value = document.body.getAttribute("data-utilisateur") || "";
      var label = document.createElement("label");
      label.className = "code toujours";
      label.textContent = T("Code 2FA") + " ";
      champ = document.createElement("input");
      champ.id = "totp-boite"; champ.name = "totp";
      champ.setAttribute("aria-label", T("Code 2FA à usage unique (TOTP)"));
      champ.type = "text"; champ.inputMode = "numeric"; champ.autocomplete = "one-time-code";
      champ.pattern = "[0-9 ]{6,7}"; champ.maxLength = 7; champ.required = true; champ.placeholder = "123456";
      label.appendChild(champ);
      var boutons = document.createElement("div");
      boutons.className = "ligne";
      var non = document.createElement("button");
      non.type = "button"; non.className = "secondaire"; non.textContent = T("Annuler");
      non.addEventListener("click", function () { suite = null; boite.close(); });
      var oui = document.createElement("button");
      oui.textContent = T("Valider");
      boutons.appendChild(non); boutons.appendChild(oui);
      f.appendChild(titre); f.appendChild(texte); f.appendChild(u); f.appendChild(label); f.appendChild(boutons);
      f.addEventListener("submit", function () {
        var s = suite, code = champ.value;
        suite = null;
        if (s) { window.setTimeout(function () { s(code); }, 0); }
      });
      boite.appendChild(f);
      document.body.appendChild(boite);
    }
    suite = apres;
    champ.value = "";
    boite.showModal();
    champ.focus();
  }
  // Mode administration (retour du 21/11) : ouvert seulement jusqu'à sa fin,
  // même sur une page restée ouverte longtemps (PWA). À la fin, le bandeau
  // vert laisse place au bandeau « fermé » avec son bouton « Ouvrir », et
  // le code 2FA est de nouveau demandé avant d'envoyer un formulaire.
  var resteAdmin = parseInt(document.body.getAttribute("data-mode-admin-reste") || "0", 10);
  var finAdmin = resteAdmin > 0 ? Date.now() + resteAdmin * 1000 : 0;
  function modeAdminOuvert() { return finAdmin > 0 && Date.now() < finAdmin; }
  function fermerModeAdmin() {
    finAdmin = 0;
    document.body.removeAttribute("data-mode-admin");
    var vert = document.querySelector("[data-bandeau-admin]"), ferme = document.querySelector("[data-bandeau-admin-ferme]");
    if (vert) { vert.hidden = true; }
    if (ferme) { ferme.hidden = false; }
  }
  if (finAdmin) {
    // Minuterie, et contrôle au retour sur l'appli (minuteries gelées en
    // arrière-plan sur téléphone).
    window.setTimeout(fermerModeAdmin, resteAdmin * 1000);
    document.addEventListener("visibilitychange", function () {
      if (!document.hidden && finAdmin && !modeAdminOuvert()) { fermerModeAdmin(); }
    });
  }
  document.addEventListener("submit", function (e) {
    var b = e.submitter, form = e.target;
    if (!b || !form || !form.querySelector || modeAdminOuvert()) { return; }
    var besoin = b.hasAttribute("data-code");
    if (besoin && b.getAttribute("data-code-sauf")) {
      var c = form.querySelector('input[type="checkbox"][name="' + b.getAttribute("data-code-sauf") + '"]');
      besoin = !(c && c.checked);
    }
    if (!besoin && b.getAttribute("data-code-long")) {
      var d = form.elements[b.getAttribute("data-code-long")];
      besoin = !!d && secondes(d.value) > 86400;
    }
    if (!besoin) { return; }
    var saisi = form.querySelector('input[name="code"]');
    if (saisi && saisi.value.trim() !== "") { return; } // code déjà là : on envoie
    e.preventDefault();
    demander(function (code) {
      if (!saisi) {
        saisi = document.createElement("input");
        saisi.type = "hidden"; saisi.name = "code";
        form.appendChild(saisi);
      }
      saisi.value = code;
      // Même bouton (son nom et sa valeur partent avec le formulaire).
      if (form.requestSubmit) { form.requestSubmit(b); } else { form.submit(); }
    });
  });
})();

// Téléphone (SPEC § 34.4) : bouton « Plus » de la barre du bas. Il ouvre ou
// ferme tout le menu, affiché en plein écran au-dessus de la barre.
(function () {
  var appli = document.getElementById("appli");
  var plus = document.querySelector("[data-menu-plus]");
  if (!appli || !plus) { return; }
  function regler(ouvert) {
    appli.classList.toggle("ouvert", ouvert);
    document.body.classList.toggle("menu-ouvert", ouvert);
    plus.setAttribute("aria-expanded", ouvert ? "true" : "false");
    plus.classList.toggle("actif", ouvert);
  }
  plus.addEventListener("click", function () { regler(!appli.classList.contains("ouvert")); });
  document.addEventListener("keydown", function (e) { if (e.key === "Escape") { regler(false); } });
  // « Aller à… » depuis le menu ouvert : le menu se referme derrière la recherche.
  document.addEventListener("click", function (e) {
    if (e.target.closest && e.target.closest("[data-aller]")) { regler(false); }
  });
})();

// Téléphone : tableaux marqués data-cartes affichés en cartes (une par
// ligne), chaque valeur précédée du titre de sa colonne. Le titre est copié
// ici dans data-label ; sans JavaScript, le tableau reste un tableau que
// l'on fait défiler de côté.
//
// Aussi, sans marque : tout tableau d'au moins 3 colonnes posé dans un cadre
// à défilement (.defile), sauf les tableaux-formulaires, les matrices et
// ceux marqués data-sans-cartes (audit d'affichage du 19/11 : sur téléphone,
// ces tableaux écrasaient leurs colonnes).
(function () {
  var AUTO = ".defile > table:not([data-cartes]):not([data-sans-cartes]):not(.formulaire):not(.matrice):not(.logs-groupes)";
  function etiqueter() {
    document.querySelectorAll(AUTO).forEach(function (t) {
      var tete = t.tHead && t.tHead.rows[0];
      // Tableaux d'un tableau de bord (maquette du 26/11) : gardés en lignes
      // compactes, défilement de côté (une carte par machine : page sans fin).
      if (t.closest(".corps-tableau")) { t.setAttribute("data-sans-cartes", ""); return; }
      if (tete && tete.cells.length >= 3) { t.setAttribute("data-cartes", ""); }
    });
    document.querySelectorAll("table[data-cartes]").forEach(function (t) {
      var tete = t.tHead && t.tHead.rows[0];
      if (!tete) { return; }
      var noms = Array.prototype.map.call(tete.cells, function (th) { return th.textContent.trim(); });
      Array.prototype.forEach.call(t.tBodies, function (corps) {
        Array.prototype.forEach.call(corps.rows, function (ligne) {
          Array.prototype.forEach.call(ligne.cells, function (c, i) {
            if (!c.hasAttribute("data-label")) { c.setAttribute("data-label", noms[i] || ""); }
            // Texte long (phrase de l'audit, résumé…) : titre au-dessus,
            // texte sur toute la largeur, au lieu d'une colonne étroite.
            if (i > 0 && c.textContent.trim().length > 36) { c.setAttribute("data-long", ""); }
            // Plusieurs morceaux (texte + pastille, texte + lien) : regroupés
            // dans un seul bloc aligné à droite, sinon la carte les écarte
            // aux deux bords (« 0.5.0 ……… Mise à jour en échec »).
            if (i > 0 && !c.hasAttribute("data-groupe") && c.childNodes.length > 1) {
              var bloc = document.createElement("span");
              bloc.className = "valeur-carte";
              while (c.firstChild) { bloc.appendChild(c.firstChild); }
              c.appendChild(bloc);
              c.setAttribute("data-groupe", "");
            }
          });
        });
      });
      t.classList.add("en-cartes");
    });
  }
  etiqueter();
  document.addEventListener("mirador:fragment", etiqueter);
})();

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
      var avant = b.textContent;
      b.textContent = T("Copié ✓");
      setTimeout(function () { b.textContent = avant; }, 1500);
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
  document.querySelectorAll("details[data-memoire-ouvert]").forEach(function (d) {
    var cle = "mirador.ouvert." + d.getAttribute("data-memoire-ouvert");
    var ouvert = false;
    try { ouvert = window.localStorage.getItem(cle) === "1"; } catch (e) { /* navigateur sans stockage */ }
    if (d.hasAttribute("data-ouvrir") || ouvert) { d.open = true; }
    // L'écoute commence après l'ouverture d'office : seul un clic est retenu.
    window.setTimeout(function () {
      d.addEventListener("toggle", function () {
        try { window.localStorage.setItem(cle, d.open ? "1" : "0"); } catch (e) { /* rien */ }
      });
    }, 0);
  });
})();

// Onglets qui filtrent les lignes d'un tableau (SPEC § 42.2) :
// <p data-onglets-lignes="nom"><button data-filtre="echec">…</button></p> et
// <table data-lignes-filtrees="nom"> dont les lignes ont data-groupes="echec …".
// Le filtre « Filtrer ce tableau » reste indépendant (attribut à part).
(function () {
  "use strict";
  document.querySelectorAll("[data-onglets-lignes]").forEach(function (barre) {
    var table = document.querySelector('table[data-lignes-filtrees="' + barre.getAttribute("data-onglets-lignes") + '"]');
    if (!table) { return; }
    barre.addEventListener("click", function (e) {
      var b = e.target.closest("button[data-filtre]");
      if (!b) { return; }
      var f = b.getAttribute("data-filtre");
      barre.querySelectorAll("button[data-filtre]").forEach(function (x) {
        x.classList.toggle("actif", x === b);
        x.setAttribute("aria-pressed", x === b ? "true" : "false");
      });
      Array.prototype.forEach.call(table.tBodies[0].rows, function (l) {
        var g = " " + (l.getAttribute("data-groupes") || "") + " ";
        if (f === "" || g.indexOf(" " + f + " ") >= 0) { l.removeAttribute("data-onglet-cache"); }
        else { l.setAttribute("data-onglet-cache", ""); }
      });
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

// Frise d'un incident (SPEC § 54) : position des points et de la bande
// (data-x, data-l en %), posée par le script (pas de style dans la page).
(function () {
  document.querySelectorAll(".frise [data-x]").forEach(function (e) {
    var x = parseFloat(e.getAttribute("data-x"));
    if (isNaN(x)) { return; }
    e.style.left = Math.max(0, Math.min(100, x)) + "%";
    var l = parseFloat(e.getAttribute("data-l"));
    if (!isNaN(l)) { e.style.width = Math.max(0.5, Math.min(100 - x, l)) + "%"; }
  });
  // Textes de la frise rangés en lignes, au-dessus et au-dessous de l'axe :
  // chacun va sur la première ligne où il ne touche pas son voisin, et
  // reste dans le cadre (audit du 19/11 : textes superposés et coupés).
  // Les points restent sur l'axe ; la frise grandit si besoin.
  function ranger(f) {
    var W = f.clientWidth, evs = Array.prototype.slice.call(f.querySelectorAll(".ev[data-x]"));
    if (!W || !evs.length) { return; }
    f.classList.add("rangee-js");
    f.querySelectorAll(".pt").forEach(function (p) { p.remove(); });
    var larg = Math.min(130, Math.max(90, W * 0.3)), fins = { haut: [], bas: [] };
    evs.sort(function (a, b) { return parseFloat(a.getAttribute("data-x")) - parseFloat(b.getAttribute("data-x")); });
    evs.forEach(function (e, k) {
      e.style.width = larg + "px";
      var cx = parseFloat(e.getAttribute("data-x")) / 100 * W;
      var g = Math.max(0, Math.min(W - larg, cx - larg / 2));
      e.cx = cx; e.g = g;
      var cotes = k % 2 ? ["bas", "haut"] : ["haut", "bas"];
      for (var n = 0; ; n++) {
        var pris = cotes.find(function (c) { return fins[c][n] === undefined || fins[c][n] + 6 <= g; });
        if (pris) { e.cote = pris; e.ligne = n; fins[pris][n] = g + larg; break; }
      }
      e.classList.toggle("haut", e.cote === "haut");
    });
    var hauteurs = { haut: [], bas: [] };
    evs.forEach(function (e) { var h = hauteurs[e.cote]; h[e.ligne] = Math.max(h[e.ligne] || 0, e.offsetHeight); });
    function cumul(t, n) { var s = 0; for (var i = 0; i < n; i++) { s += (t[i] || 0) + 8; } return s; }
    var y = 10 + cumul(hauteurs.haut, hauteurs.haut.length) + 10;
    f.style.height = (y + 10 + cumul(hauteurs.bas, hauteurs.bas.length) + 6) + "px";
    var axe = f.querySelector(".axe"), bande = f.querySelector(".bande");
    if (axe) { axe.style.top = (y - 1) + "px"; }
    if (bande) { bande.style.top = (y - 6) + "px"; }
    evs.forEach(function (e) {
      e.style.left = e.g + "px";
      e.style.top = (e.cote === "haut" ? y - 12 - cumul(hauteurs.haut, e.ligne) - (hauteurs.haut[e.ligne] || 0) : y + 12 + cumul(hauteurs.bas, e.ligne)) + "px";
      var i = e.querySelector("i"), p = document.createElement("span");
      p.className = "pt " + (i ? i.className : "");
      p.style.left = (e.cx - 7) + "px"; p.style.top = (y - 7) + "px";
      f.appendChild(p);
    });
  }
  function tout() { document.querySelectorAll(".frise").forEach(ranger); }
  tout();
  var minuteur;
  window.addEventListener("resize", function () { clearTimeout(minuteur); minuteur = setTimeout(tout, 150); });
})();

// Page d'une machine en onglets (SPEC § 66) : <nav data-onglets-panneaux>
// avec des liens data-onglet="nom", et des blocs data-panneau-onglet="nom".
// Un seul panneau visible ; l'onglet est dans l'adresse (#nom) et retenu
// par ce navigateur. Un lien vers un bloc d'un panneau (#sondes, #modeles…)
// ouvre son panneau. Sans JavaScript : tout reste visible.
(function () {
  var nav = document.querySelector("[data-onglets-panneaux]");
  if (!nav) { return; }
  var cle = "mirador-onglet-" + nav.getAttribute("data-onglets-panneaux");
  var liens = Array.prototype.slice.call(nav.querySelectorAll("[data-onglet]"));
  var panneaux = Array.prototype.slice.call(document.querySelectorAll("[data-panneau-onglet]"));
  if (!liens.length || !panneaux.length) { return; }
  function existe(nom) { return liens.some(function (a) { return a.getAttribute("data-onglet") === nom; }); }
  function montrer(nom, garder) {
    liens.forEach(function (a) {
      var actif = a.getAttribute("data-onglet") === nom;
      a.classList.toggle("actif", actif);
      if (actif) { a.setAttribute("aria-current", "page"); } else { a.removeAttribute("aria-current"); }
    });
    panneaux.forEach(function (p) { p.hidden = p.getAttribute("data-panneau-onglet") !== nom; });
    // Les courbes d'un panneau caché se dessinent quand il devient visible.
    window.dispatchEvent(new Event("resize"));
    if (garder) { try { window.localStorage.setItem(cle, nom); } catch (e) { /* stockage refusé */ } }
  }
  // Onglet à montrer pour une ancre : l'onglet lui-même, ou le panneau qui
  // contient le bloc visé.
  function ongletDe(ancre) {
    if (!ancre) { return ""; }
    if (existe(ancre)) { return ancre; }
    var cible = document.getElementById(ancre);
    var p = cible && cible.closest ? cible.closest("[data-panneau-onglet]") : null;
    return p ? p.getAttribute("data-panneau-onglet") : "";
  }
  function depuisAdresse() {
    var ancre = decodeURIComponent(window.location.hash.slice(1));
    var nom = ongletDe(ancre);
    if (nom) {
      montrer(nom, false);
      // Bloc précis : on y va une fois son panneau visible.
      if (ancre !== nom) { var c = document.getElementById(ancre); if (c) { c.scrollIntoView(); } }
      return true;
    }
    return false;
  }
  var force = nav.getAttribute("data-onglet-force");
  if (force && existe(force)) {
    montrer(force, false); // choisi par la page (ex. machine choisie dans « Ajouter une sonde »)
  } else if (!depuisAdresse()) {
    var memo = "";
    try { memo = window.localStorage.getItem(cle) || ""; } catch (e) { /* stockage refusé */ }
    montrer(existe(memo) ? memo : liens[0].getAttribute("data-onglet"), false);
  }
  nav.addEventListener("click", function (ev) {
    var a = ev.target.closest ? ev.target.closest("[data-onglet]") : null;
    if (!a) { return; }
    ev.preventDefault();
    var nom = a.getAttribute("data-onglet");
    montrer(nom, true);
    if (window.history && window.history.replaceState) { window.history.replaceState(null, "", "#" + nom); }
  });
  window.addEventListener("hashchange", depuisAdresse);
})();

// Liste qui envoie son formulaire dès qu'on choisit (data-envoi-auto) : le
// bouton reste pour un navigateur sans JavaScript.
document.addEventListener("change", function (ev) {
  var c = ev.target;
  if (c && c.hasAttribute && c.hasAttribute("data-envoi-auto") && c.form && (c.value || !c.required)) { c.form.submit(); }
});

// Téléphone : l'onglet actif d'une ligne d'onglets qui défile de côté est
// amené dans l'écran (audit du 19/11 : onglets sur une seule ligne).
// Fondu sur le bord qui cache encore des onglets (retour du 20/11).
(function () {
  function bords(nav) {
    var reste = nav.scrollWidth - nav.clientWidth;
    nav.classList.toggle("plus-g", reste > 2 && nav.scrollLeft > 2);
    nav.classList.toggle("plus-d", reste > 2 && nav.scrollLeft < reste - 2);
  }
  document.querySelectorAll(".onglets").forEach(function (nav) {
    var a = nav.querySelector(".actif, [aria-current]");
    if (a && nav.scrollWidth > nav.clientWidth) {
      nav.scrollLeft = Math.max(0, a.offsetLeft - nav.offsetLeft - (nav.clientWidth - a.offsetWidth) / 2);
    }
    bords(nav);
    nav.addEventListener("scroll", function () { bords(nav); }, { passive: true });
  });
  window.addEventListener("resize", function () { document.querySelectorAll(".onglets").forEach(bords); });
})();

// Téléphone : longues aides (plus de 140 caractères) repliées sur deux
// lignes, avec « Lire la suite » : les données arrivent dès le premier
// écran (audit du 19/11). « Sans aides » (menu) les cache toujours toutes.
(function () {
  if (!window.matchMedia || !window.matchMedia("(max-width: 640px)").matches) { return; }
  // Aides, et paragraphes d'introduction posés directement sous le titre.
  document.querySelectorAll("main .aide, main > p.sous, main > p:not([class])").forEach(function (el) {
    if (el.parentElement.closest(".aide") || el.closest("form, table, details") || el.textContent.trim().length <= 140) { return; }
    el.classList.add("aide-repliee");
    var b = document.createElement("button");
    b.type = "button";
    b.className = "lien lire-suite";
    b.textContent = T("Lire la suite");
    b.setAttribute("aria-expanded", "false");
    b.addEventListener("click", function () {
      var ouvert = el.classList.toggle("aide-repliee") === false;
      b.textContent = ouvert ? T("Réduire") : T("Lire la suite");
      b.setAttribute("aria-expanded", ouvert ? "true" : "false");
    });
    el.insertAdjacentElement("afterend", b);
  });
})();

// Logs : lignes semblables repliées (SPEC § 77). Le serveur marque les
// lignes ; ici, la case « Replier les lignes semblables » (retenue par ce
// navigateur) et « tout voir » d'un groupe. Sans JavaScript : tout visible.
(function () {
  var t = document.querySelector("[data-logs-table]"), caseR = document.querySelector("[data-replier-semblables]");
  if (!t) { return; }
  var cle = "mirador-logs-replier", replier = true;
  try { replier = window.localStorage.getItem(cle) !== "0"; } catch (e) { /* stockage refusé */ }
  t.classList.toggle("replie-semblables", replier);
  if (caseR) {
    caseR.checked = replier;
    caseR.addEventListener("change", function () {
      t.classList.toggle("replie-semblables", caseR.checked);
      try { window.localStorage.setItem(cle, caseR.checked ? "1" : "0"); } catch (e) { /* rien */ }
    });
  }
  t.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-ouvrir-groupe]");
    if (!b) { return; }
    e.stopPropagation();
    var ouvert = b.getAttribute("aria-expanded") !== "true";
    b.setAttribute("aria-expanded", ouvert ? "true" : "false");
    t.querySelectorAll('tr.logs-semblable[data-groupe="' + b.getAttribute("data-ouvrir-groupe") + '"]').forEach(function (tr) { tr.classList.toggle("montree", ouvert); });
    b.querySelector("u").textContent = ouvert ? T("replier") : T("tout voir");
  });
})();

// Menu réorganisable (SPEC § 79) : « Modifier le menu » passe le menu en
// édition. Ordinateur : glisser une entrée dans son groupe ; téléphone :
// flèches ↑ ↓ (plus sûr au doigt) et choix des raccourcis de la barre du
// bas. L'œil masque une entrée (pas Réglages ni Sécurité). « Terminé »
// enregistre pour ce mode (ordinateur ou téléphone), avec le compte.
(function () {
  var bouton = document.querySelector("[data-modifier-menu]");
  var nav = document.querySelector("[data-menu-principal]");
  var appli = document.getElementById("appli");
  if (!bouton || !nav) { return; }
  var csrf = (document.querySelector('input[name="csrf"]') || {}).value || "";
  function tel() { return window.matchMedia && window.matchMedia("(max-width: 640px)").matches; }
  function liens() { return Array.prototype.slice.call(nav.querySelectorAll("a[data-cle]")); }
  // Groupe d'une entrée : le titre de groupe qui la précède dans le document.
  function groupeDe(a) { for (var x = a.previousElementSibling; x; x = x.previousElementSibling) { if (x.classList.contains("groupe")) { return x; } } return null; }
  function rang(el, prefixe) {
    var m = (" " + el.className + " ").match(new RegExp(" " + prefixe + "-(\\d+) "));
    return m ? parseInt(m[1], 10) : 0;
  }
  var enEdition = false, etaitReplie = false, glisse = null, bas = [];
  function oeil(a) {
    var o = a.querySelector("[data-oeil]");
    if (o) { o.textContent = a.classList.contains("masque") ? "🙈" : "👁"; o.title = a.classList.contains("masque") ? T("Afficher") : T("Masquer"); }
  }
  function fleches() {
    liens().forEach(function (a) {
      var h = a.querySelector("[data-haut]"), b = a.querySelector("[data-bas]");
      var p = a.previousElementSibling, n = a.nextElementSibling;
      if (h) { h.disabled = !p || p.tagName !== "A"; }
      if (b) { b.disabled = !n || n.tagName !== "A"; }
    });
  }
  function commencer() {
    enEdition = true;
    var mode = tel() ? "tel" : "ordi", p = mode === "tel" ? "t" : "o";
    etaitReplie = appli && appli.classList.contains("replie");
    if (etaitReplie && !tel()) { appli.classList.remove("replie"); }
    // Ranger les éléments dans l'ordre affiché, puis tout montrer.
    var tous = Array.prototype.slice.call(nav.children);
    tous.sort(function (x, y) { return rang(x, p) - rang(y, p); });
    tous.forEach(function (x) { nav.appendChild(x); });
    liens().forEach(function (a) {
      if (a.classList.contains("cache-" + p)) { a.classList.add("masque"); }
      var outils = document.createElement("span");
      outils.className = "menu-outils";
      var fixe = a.classList.contains("fixe");
      outils.innerHTML = (mode === "tel" ? '<button type="button" data-haut aria-label="' + T("Monter") + '">↑</button><button type="button" data-bas aria-label="' + T("Descendre") + '">↓</button>'
        : '<span class="poignee" aria-hidden="true">⋮⋮</span>') +
        '<button type="button" data-oeil' + (fixe ? " disabled title=\"" + T("Toujours affiché") + "\"" : "") + "></button>";
      a.appendChild(outils);
      a.setAttribute("draggable", mode === "ordi" ? "true" : "false");
      oeil(a);
    });
    var tete = document.createElement("div");
    tete.className = "edition-tete";
    tete.innerHTML = "<b>" + (mode === "tel" ? T("Menu · téléphone") : T("Menu · ordinateur")) + '</b><button type="button" class="secondaire" data-annuler>' + T("Annuler") +
      '</button><button type="button" class="secondaire" data-defaut>' + T("Par défaut") + '</button><button type="button" data-termine>' + T("Terminé") + "</button>";
    nav.insertBefore(tete, nav.firstChild);
    if (mode === "tel") {
      bas = (document.querySelector("[data-menu-bas]") || {}).getAttribute ? document.querySelector("[data-menu-bas]").getAttribute("data-menu-bas").split(" ") : [];
      var zone = document.createElement("div");
      zone.className = "edition-bas";
      zone.innerHTML = "<p>" + T("Barre du bas : jusqu'à 4 raccourcis, dans l'ordre des touches") + "</p><div></div>";
      liens().forEach(function (a) {
        var b = document.createElement("button");
        b.type = "button";
        b.textContent = a.querySelector(".txt").textContent;
        b.setAttribute("data-raccourci", a.getAttribute("data-cle"));
        zone.querySelector("div").appendChild(b);
      });
      tete.after(zone);
      majBas();
    }
    nav.classList.add("edition");
    bouton.hidden = true;
    fleches();
    avant = photo();
  }
  // photo : ordre, entrées masquées et barre du bas, pour savoir si quelque
  // chose a changé depuis le début de l'édition.
  var avant = "";
  function photo() {
    return JSON.stringify([liens().map(function (x) { return x.getAttribute("data-cle") + (x.classList.contains("masque") ? "-" : ""); }), bas]);
  }
  function majBas() {
    nav.querySelectorAll("[data-raccourci]").forEach(function (b) {
      var i = bas.indexOf(b.getAttribute("data-raccourci"));
      b.setAttribute("aria-pressed", i >= 0 ? "true" : "false");
      b.textContent = (i >= 0 ? (i + 1) + ". " : "") + b.textContent.replace(/^\d\. /, "");
    });
  }
  function envoyer(corps) {
    fetch("/account/menu", { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json", "X-CSRF": csrf, "X-Requested-With": "mirador" }, body: JSON.stringify(corps) })
      .then(function (r) {
        if (r.ok) { window.location.reload(); return; }
        return r.text().then(function (t) { window.alert(mettre(T("Menu non enregistré : %s"), t)); });
      })
      .catch(function () { window.alert(T("Menu non enregistré : serveur injoignable")); });
  }
  bouton.addEventListener("click", function (e) { e.preventDefault(); if (!enEdition) { commencer(); } });
  nav.addEventListener("click", function (e) {
    if (!enEdition) { return; }
    var t = e.target.closest("button, a");
    if (!t) { return; }
    e.preventDefault(); // en édition, un lien ne part pas
    var a = t.closest("a[data-cle]");
    var mode = nav.querySelector("[data-raccourci]") ? "tel" : "ordi";
    if (t.hasAttribute("data-oeil") && a && !t.disabled) { a.classList.toggle("masque"); oeil(a); }
    else if (t.hasAttribute("data-haut") && a) { var p = a.previousElementSibling; if (p && p.tagName === "A") { nav.insertBefore(a, p); } fleches(); }
    else if (t.hasAttribute("data-bas") && a) { var n = a.nextElementSibling; if (n && n.tagName === "A") { nav.insertBefore(n, a); } fleches(); }
    else if (t.hasAttribute("data-raccourci")) {
      var c = t.getAttribute("data-raccourci"), i = bas.indexOf(c);
      if (i >= 0) { bas.splice(i, 1); } else if (bas.length < 4) { bas.push(c); }
      majBas();
    }
    else if (t.hasAttribute("data-annuler")) { window.location.reload(); }
    else if (t.hasAttribute("data-defaut")) { envoyer({ mode: mode, defaut: true }); }
    else if (t.hasAttribute("data-termine")) {
      if (mode === "tel" && bas.length === 0) { window.alert(T("Choisir au moins un raccourci pour la barre du bas.")); return; }
      envoyer({ mode: mode, ordre: liens().map(function (x) { return x.getAttribute("data-cle"); }),
        caches: liens().filter(function (x) { return x.classList.contains("masque"); }).map(function (x) { return x.getAttribute("data-cle"); }),
        bas: mode === "tel" ? bas : null });
    }
  });
  // Échap : quitte l'édition, sauf s'il fermait une boîte ; avec des
  // changements, confirmation avant de les perdre (SPEC § 182).
  document.addEventListener("keydown", function (e) {
    if (!enEdition || e.key !== "Escape" || !echapLibre(e)) { return; }
    if (photo() !== avant && !window.confirm(T("Abandonner les changements du menu ?"))) { return; }
    window.location.reload();
  });
  // Glisser-déposer (ordinateur), seulement dans le même groupe.
  nav.addEventListener("dragstart", function (e) {
    var a = e.target.closest && e.target.closest("a[data-cle]");
    if (!enEdition || !a) { return; }
    glisse = a;
    a.classList.add("glisse");
    if (e.dataTransfer) { e.dataTransfer.effectAllowed = "move"; e.dataTransfer.setData("text/plain", a.getAttribute("data-cle")); }
  });
  nav.addEventListener("dragover", function (e) {
    var a = e.target.closest && e.target.closest("a[data-cle]");
    if (!glisse || !a || a === glisse || groupeDe(a) !== groupeDe(glisse)) { return; }
    e.preventDefault();
    var r = a.getBoundingClientRect();
    nav.insertBefore(glisse, e.clientY > r.top + r.height / 2 ? a.nextElementSibling : a);
  });
  nav.addEventListener("dragend", function () { if (glisse) { glisse.classList.remove("glisse"); glisse = null; } });
})();

// Vue d'ensemble réorganisable (SPEC § 83) : « Modifier la vue » passe les
// cartes en édition. Ordinateur : glisser une carte (les tuiles entre
// elles, les blocs entre eux) ; téléphone : flèches ↑ ↓. L'œil masque une
// carte. « Terminé » enregistre pour ce mode, avec le compte.
(function () {
  var csrf = (document.querySelector('input[name="csrf"]') || {}).value || "";
  var enEdition = false, glisse = null;
  function tel() { return window.matchMedia && window.matchMedia("(max-width: 640px)").matches; }
  function rang(el, p) { var m = (" " + el.className + " ").match(new RegExp(" " + p + "-(\\d+) ")); return m ? parseInt(m[1], 10) : 0; }
  function zone() { return document.querySelector("[data-accueil]"); }
  function cartes(parent) { return Array.prototype.slice.call(parent.children).filter(function (x) { return x.hasAttribute("data-bloc"); }); }
  function oeil(b) {
    var o = b.querySelector(":scope > .outils-bloc [data-oeil]");
    if (o) { o.textContent = b.classList.contains("masque") ? "🙈" : "👁"; o.title = b.classList.contains("masque") ? T("Afficher") : T("Masquer"); }
  }
  function fleches(parent) {
    var l = cartes(parent).filter(function (x) { return !x.classList.contains("vide-edition"); });
    l.forEach(function (b, i) {
      var h = b.querySelector(":scope > .outils-bloc [data-haut]"), d = b.querySelector(":scope > .outils-bloc [data-bas]");
      if (h) { h.disabled = i === 0; }
      if (d) { d.disabled = i === l.length - 1; }
    });
  }
  function commencer() {
    var z = zone();
    if (!z) { return; }
    enEdition = true;
    var mode = tel() ? "tel" : "ordi", p = mode === "tel" ? "t" : "o";
    var racine = z.parentElement;
    racine.classList.add("edition-accueil");
    [z, z.querySelector(".kpis")].forEach(function (parent) {
      if (!parent) { return; }
      var l = cartes(parent);
      l.sort(function (x, y) { return rang(x, p) - rang(y, p); });
      l.forEach(function (b) {
        parent.appendChild(b);
        if (b.classList.contains("cache-" + p)) { b.classList.add("masque"); }
        b.classList.remove("cache-o", "cache-t");
        if (!b.textContent.trim() && !b.querySelector("table, svg")) { b.classList.add("vide-edition"); return; }
        if (b.tagName === "DIV" && !b.classList.contains("grille") && (b.classList.contains("kpis") || !b.querySelector("h2"))) {
          var t = document.createElement("span");
          t.className = "titre-bloc-edition";
          t.textContent = b.getAttribute("data-titre");
          b.insertBefore(t, b.firstChild);
        }
        var outils = document.createElement("span");
        outils.className = "outils-bloc";
        outils.innerHTML = (mode === "tel" ? '<button type="button" data-haut aria-label="' + T("Monter") + '">↑</button><button type="button" data-bas aria-label="' + T("Descendre") + '">↓</button>'
          : '<span class="poignee" aria-hidden="true" title="' + T("Glisser") + '">⋮⋮</span>') + '<button type="button" data-oeil></button>';
        b.appendChild(outils);
        b.setAttribute("draggable", mode === "ordi" ? "true" : "false");
        oeil(b);
      });
      fleches(parent);
    });
    var tete = document.createElement("div");
    tete.className = "bandeau-edition-accueil";
    tete.innerHTML = "<b>" + (mode === "tel" ? T("Vue d'ensemble · téléphone — flèches pour déplacer, œil pour masquer")
      : T("Vue d'ensemble · ordinateur — glisser les cartes (par ⋮⋮ pour les grands blocs), œil pour masquer")) + "</b>" +
      '<button type="button" class="secondaire" data-annuler>' + T("Annuler") + '</button><button type="button" class="secondaire" data-defaut>' + T("Par défaut") +
      '</button><button type="button" data-termine>' + T("Terminé") + "</button>";
    z.parentElement.insertBefore(tete, z);
    var b = document.querySelector("[data-modifier-accueil]");
    if (b) { b.hidden = true; }
    avant = photo();
  }
  // photo : ordre et cartes masquées, pour savoir si quelque chose a
  // changé depuis le début de l'édition (Échap, SPEC § 182).
  var avant = "";
  function photo() {
    var z = zone();
    if (!z) { return ""; }
    var tous = cartes(z.querySelector(".kpis") || z).concat(cartes(z));
    return tous.map(function (x) { return x.getAttribute("data-bloc") + (x.classList.contains("masque") ? "-" : ""); }).join(" ");
  }
  function envoyer(corps) {
    fetch("/account/home", { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json", "X-CSRF": csrf, "X-Requested-With": "mirador" }, body: JSON.stringify(corps) })
      .then(function (r) {
        if (r.ok) { window.location.reload(); return; }
        return r.text().then(function (t) { window.alert(mettre(T("Vue non enregistrée : %s"), t)); });
      })
      .catch(function () { window.alert(T("Vue non enregistrée : serveur injoignable")); });
  }
  document.addEventListener("click", function (e) {
    var t = e.target.closest && e.target.closest("button, a");
    if (!t) { return; }
    if (t.hasAttribute("data-modifier-accueil")) { e.preventDefault(); if (!enEdition) { commencer(); } return; }
    if (!enEdition || !t.closest(".edition-accueil")) { return; }
    e.preventDefault(); // en édition, une carte ne s'ouvre pas
    var z = zone(), b = t.closest("[data-bloc]");
    var mode = z.querySelector("[data-haut]") ? "tel" : "ordi";
    if (t.hasAttribute("data-oeil") && b) { b.classList.toggle("masque"); oeil(b); }
    else if (t.hasAttribute("data-haut") && b) {
      var pr = b.previousElementSibling;
      while (pr && pr.classList.contains("vide-edition")) { pr = pr.previousElementSibling; }
      if (pr && pr.hasAttribute("data-bloc")) { b.parentElement.insertBefore(b, pr); }
      fleches(b.parentElement);
    }
    else if (t.hasAttribute("data-bas") && b) {
      var n = b.nextElementSibling;
      while (n && n.classList.contains("vide-edition")) { n = n.nextElementSibling; }
      if (n && n.hasAttribute("data-bloc")) { b.parentElement.insertBefore(n, b); }
      fleches(b.parentElement);
    }
    else if (t.hasAttribute("data-annuler")) { window.location.reload(); }
    else if (t.hasAttribute("data-defaut")) { envoyer({ mode: mode, defaut: true }); }
    else if (t.hasAttribute("data-termine")) {
      var tous = cartes(z.querySelector(".kpis") || z).concat(cartes(z));
      if (tous.every(function (x) { return x.classList.contains("masque") || x.classList.contains("vide-edition"); })) { window.alert(T("Garder au moins une carte.")); return; }
      envoyer({ mode: mode, ordre: tous.map(function (x) { return x.getAttribute("data-bloc"); }),
        caches: tous.filter(function (x) { return x.classList.contains("masque"); }).map(function (x) { return x.getAttribute("data-bloc"); }) });
    }
  }, true);
  // Échap : quitte l'édition, sauf s'il fermait une boîte ; avec des
  // changements, confirmation avant de les perdre (SPEC § 182).
  document.addEventListener("keydown", function (e) {
    if (!enEdition || e.key !== "Escape" || !echapLibre(e)) { return; }
    if (photo() !== avant && !window.confirm(T("Abandonner les changements de la vue ?"))) { return; }
    window.location.reload();
  });
  document.addEventListener("dragstart", function (e) {
    var b = enEdition && e.target.closest && e.target.closest("[data-bloc]");
    if (!b || !b.closest(".edition-accueil")) { return; }
    glisse = b;
    b.classList.add("glisse");
    if (e.dataTransfer) { e.dataTransfer.effectAllowed = "move"; e.dataTransfer.setData("text/plain", b.getAttribute("data-bloc")); }
  });
  document.addEventListener("dragover", function (e) {
    if (!glisse) { return; }
    var b = e.target.closest && e.target.closest("[data-bloc]");
    // Une tuile reste parmi les tuiles, un bloc parmi les blocs.
    while (b && b.parentElement !== glisse.parentElement) { b = b.parentElement && b.parentElement.closest("[data-bloc]"); }
    if (!b || b === glisse) { return; }
    e.preventDefault();
    var r = b.getBoundingClientRect();
    var apres = glisse.parentElement.classList.contains("kpis") ? e.clientX > r.left + r.width / 2 : e.clientY > r.top + r.height / 2;
    glisse.parentElement.insertBefore(glisse, apres ? b.nextElementSibling : b);
  });
  document.addEventListener("dragend", function () { if (glisse) { glisse.classList.remove("glisse"); glisse = null; } });
})();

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
  var racine = document.documentElement, h1 = null, obs = null;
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
    if (obs) { obs.disconnect(); }
    if (h1 && window.IntersectionObserver) {
      // Le titre est « caché » quand il passe sous la barre (hauteur de la barre).
      obs = new IntersectionObserver(function (e) { racine.classList.toggle("titre-cache", !e[0].isIntersecting); },
        { rootMargin: "-" + Math.round(barre.getBoundingClientRect().height) + "px 0px 0px 0px" });
      obs.observe(h1);
    } else {
      racine.classList.toggle("titre-cache", !h1 && window.scrollY > 40);
    }
  }
  function defile() {
    racine.classList.toggle("defile", window.scrollY > 4);
    if (!h1) { racine.classList.toggle("titre-cache", window.scrollY > 40); }
  }
  suivreTitre();
  defile();
  window.addEventListener("scroll", defile, { passive: true });
  document.addEventListener("mirador:fragment", suivreTitre);
})();

// « En ce moment » en direct sur la page d'une machine (SPEC § 97 ; retour
// du 20/11 : « En direct » et « En ce moment » réunis, courbes plus
// lisibles). Flux d'un relevé par seconde (EventSource), ouvert tant que la
// page est visible (et l'onglet « Vue d'ensemble » affiché) ; fermé 30 s
// après que la page est cachée, ou sur « Pause » ; le serveur coupe au bout
// de 15 min (« Continuer en direct »). Les valeurs sont posées avec
// textContent : rien de ce que l'agent envoie n'est lu comme du HTML.
//
// Courbes : 2 min glissantes, placées selon l'heure du relevé (« −2 min …
// maintenant ») ; surface remplie, lignes de repère, seuil du modèle en
// pointillé, échelle en haut à droite ; au survol (ou au doigt), la valeur
// à cet instant. Réseau et disques : deux courbes (reçu / envoyé, lu / écrit).
(function () {
  var bloc = document.querySelector("[data-direct]");
  if (!bloc || !window.EventSource) { return; }
  var url = bloc.getAttribute("data-direct");
  var etat = bloc.querySelector("[data-direct-etat]");
  var bPause = bloc.querySelector("[data-direct-pause]"), bReprendre = bloc.querySelector("[data-direct-reprendre]");
  var corps = bloc.querySelector("[data-direct-proc]");
  var FENETRE = 120000, MAXP = 130; // 2 min de courbe
  var W = 300, H = 86, SVG = "http://www.w3.org/2000/svg";
  var points = [], src = null, ouvertLe = 0, arret = "", cacheLe = 0;
  // repriseFin : serveur redémarré il y a peu (SPEC § 183) : heure à
  // laquelle un agent d'avant 0.7.6 aura repris sa demande gardée ouverte
  // (il attend jusqu'à 6 min après une coupure) ; 0 : rien à signaler.
  var repriseFin = 0;

  // Interface en anglais (SPEC § 159) : nombres et unités à l'anglaise.
  var EN = document.documentElement.lang === "en";
  function nombre(v, d) { return v.toLocaleString(EN ? "en-US" : "fr-FR", { maximumFractionDigits: d, minimumFractionDigits: 0 }); }
  function octets(v) {
    var u = EN ? ["B", "kB", "MB", "GB", "TB"] : ["o", "Ko", "Mo", "Go", "To"], i = 0;
    while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
    return nombre(v, v < 10 && i > 0 ? 1 : 0) + " " + u[i];
  }
  function debit(v) { return octets(v) + "/s"; }
  function pct(v) { return nombre(v, 0) + " %"; }
  function duree(ms) {
    var s = Math.max(0, Math.round(ms / 1000));
    return s < 60 ? s + " s" : Math.floor(s / 60) + " min " + (s % 60 < 10 ? "0" : "") + (s % 60);
  }
  function memPct(d) { return d.mem_totale ? 100 * d.mem_utilisee / d.mem_totale : 0; }
  // Échelle « ronde » au-dessus du maximum, dans l'unité affichée (Ko, Mo,
  // Go : puissances de 1024) : 1, 2, 5, 10, 20, 50, 100, 200, 500 × l'unité.
  function echelle(max) {
    if (max <= 1024) { return 1024; }
    var u = 1;
    while (max >= 1024 * u && u < Math.pow(1024, 4)) { u *= 1024; }
    var m = max / u, pas = [1, 2, 5, 10, 20, 50, 100, 200, 500, 1000];
    for (var i = 0; i < pas.length; i++) { if (m <= pas[i]) { return pas[i] * u; } }
    return 1024 * u;
  }
  // Ce que montre chaque case : séries (valeur d'un relevé) et textes.
  var CASES = {
    cpu: { series: [function (d) { return d.cpu; }], max: 100, texte: pct, classes: ["s-cpu"] },
    mem: { series: [memPct], max: 100, texte: pct, classes: ["s-mem"] },
    net: { series: [function (d) { return d.net_recu; }, function (d) { return d.net_envoye; }], texte: debit, classes: ["s-net", "s-net2"], noms: [T("reçu"), T("envoyé")] },
    disque: { series: [function (d) { return d.disque_lu; }, function (d) { return d.disque_ecrit; }], texte: debit, classes: ["s-disque", "s-disque2"], noms: [T("lu"), T("écrit")] }
  };

  function poser(cle, val, det, classe) {
    var b = bloc.querySelector('[data-direct-val="' + cle + '"]'), s = bloc.querySelector('[data-direct-det="' + cle + '"]');
    if (b) { b.textContent = val; if (classe) { b.className = "v-" + classe; } }
    if (s && det !== null) { s.textContent = det; }
  }
  function classeSeuil(cle, v) {
    var c = bloc.querySelector('[data-case="' + cle + '"]'), s = c && parseFloat(c.getAttribute("data-seuil"));
    if (!s) { return "ok"; }
    return v >= s ? "erreur" : v >= 0.8 * s ? "attention" : "ok";
  }
  function el(nom, attrs, parent) {
    var e = document.createElementNS(SVG, nom);
    for (var k in attrs) { e.setAttribute(k, attrs[k]); }
    if (parent) { parent.appendChild(e); }
    return e;
  }
  // preparer : dessine une fois le cadre d'une courbe (repères, seuil,
  // échelle, bulle) ; les tracés sont ensuite mis à jour à chaque relevé.
  function preparer(cle) {
    var boite = bloc.querySelector('[data-direct-courbe="' + cle + '"]');
    if (!boite || boite._c) { return boite && boite._c; }
    var conf = CASES[cle], c = { boite: boite, conf: conf, traces: [] };
    var svg = el("svg", { viewBox: "0 0 " + W + " " + H, preserveAspectRatio: "none", "aria-hidden": "true" });
    [0.25, 0.5, 0.75].forEach(function (g) { el("line", { x1: 0, x2: W, y1: H * g, y2: H * g, "class": "rep" }, svg); });
    c.surface = el("polygon", { "class": "surf " + conf.classes[0], points: "" }, svg);
    conf.classes.forEach(function (k) { c.traces.push(el("polyline", { "class": "trace " + k, points: "" }, svg)); });
    var caseEl = bloc.querySelector('[data-case="' + cle + '"]'), seuil = caseEl && parseFloat(caseEl.getAttribute("data-seuil"));
    if (seuil && conf.max) {
      var y = (H - H * seuil / conf.max).toFixed(1);
      el("line", { x1: 0, x2: W, y1: y, y2: y, "class": "seuil-trait" }, svg);
    }
    c.curseur = el("line", { x1: 0, x2: 0, y1: 0, y2: H, "class": "curseur" }, svg);
    c.curseur.style.display = "none";
    boite.appendChild(svg);
    c.y = document.createElement("span"); c.y.className = "ecm-y"; boite.appendChild(c.y);
    c.bulle = document.createElement("span"); c.bulle.className = "ecm-bulle"; c.bulle.hidden = true; boite.appendChild(c.bulle);
    var axe = document.createElement("span"); axe.className = "ecm-axe";
    ["−2 min", "−1 min", T("maintenant")].forEach(function (t) { var s = document.createElement("span"); s.textContent = t; axe.appendChild(s); });
    boite.appendChild(axe);
    // Survol / doigt : valeur du relevé le plus proche.
    function montrer(e) {
      var r = boite.getBoundingClientRect(), x = ((e.touches ? e.touches[0].clientX : e.clientX) - r.left) / r.width;
      if (!points.length || x < 0 || x > 1) { cacher(); return; }
      var fin = points[points.length - 1].t, t = fin - (1 - x) * FENETRE, meilleur = null;
      points.forEach(function (d) { if (!meilleur || Math.abs(d.t - t) < Math.abs(meilleur.t - t)) { meilleur = d; } });
      if (!meilleur) { return; }
      var px = W * (1 - (fin - meilleur.t) / FENETRE);
      c.curseur.setAttribute("x1", px); c.curseur.setAttribute("x2", px); c.curseur.style.display = "";
      var morceaux = conf.series.map(function (f, i) { return (conf.noms ? conf.noms[i] + " " : "") + conf.texte(f(meilleur)); });
      var il = Math.round((fin - meilleur.t) / 1000);
      c.bulle.textContent = (il ? mettre(T("il y a %d s"), il) : T("maintenant")) + " · " + morceaux.join(" · ");
      c.bulle.style.left = Math.min(85, Math.max(15, 100 * px / W)) + "%"; // CSSOM : permis par la CSP
      c.bulle.hidden = false;
    }
    function cacher() { c.curseur.style.display = "none"; c.bulle.hidden = true; }
    boite.addEventListener("mousemove", montrer);
    boite.addEventListener("mouseleave", cacher);
    boite.addEventListener("touchstart", montrer, { passive: true });
    boite.addEventListener("touchmove", montrer, { passive: true });
    boite.addEventListener("touchend", function () { setTimeout(cacher, 1500); });
    // La case est un lien (détail) : sur la courbe, un clic ou un toucher
    // montre la valeur, il n'ouvre pas le détail.
    boite.addEventListener("click", function (e) { e.preventDefault(); e.stopPropagation(); });
    boite._c = c;
    return c;
  }
  function tracer(cle) {
    var c = preparer(cle);
    if (!c || !points.length) { return; }
    var conf = c.conf, fin = points[points.length - 1].t, max = conf.max;
    if (!max) {
      var m = 0;
      points.forEach(function (d) { conf.series.forEach(function (f) { m = Math.max(m, f(d)); }); });
      max = echelle(m * 1.1);
    }
    c.y.textContent = conf.max ? "100 %" : debit(max);
    conf.series.forEach(function (f, i) {
      var pts = [];
      points.forEach(function (d) {
        var x = W * (1 - (fin - d.t) / FENETRE);
        if (x >= 0) { pts.push(x.toFixed(1) + "," + (H - H * Math.min(1, f(d) / max)).toFixed(1)); }
      });
      c.traces[i].setAttribute("points", pts.join(" "));
      if (i === 0 && pts.length) {
        c.surface.setAttribute("points", pts[0].split(",")[0] + "," + H + " " + pts.join(" ") + " " + pts[pts.length - 1].split(",")[0] + "," + H);
      }
    });
    c.boite.hidden = false;
  }
  function cellule(tr, texte, classe) {
    var td = document.createElement("td");
    if (classe) { td.className = classe; }
    td.textContent = texte;
    tr.appendChild(td);
    return td;
  }
  function processus(liste) {
    if (!corps) { return; }
    corps.textContent = "";
    if (!liste || !liste.length) {
      var tr0 = document.createElement("tr");
      cellule(tr0, T("aucun processus lisible"), "doux").colSpan = 5;
      corps.appendChild(tr0);
      return;
    }
    var maxMem = 1;
    liste.forEach(function (p) { maxMem = Math.max(maxMem, p.mem); });
    liste.forEach(function (p) {
      var tr = document.createElement("tr");
      var td = cellule(tr, "");
      var b = document.createElement("b"); b.textContent = p.nom; td.appendChild(b);
      var s = document.createElement("small"); s.className = "doux"; s.textContent = " pid " + p.pid; td.appendChild(s);
      cellule(tr, p.util || "", "col-util");
      var tc = cellule(tr, "", "n");
      var barre = document.createElement("i"); barre.className = "barre-mini";
      barre.style.width = Math.round(Math.min(100, p.cpu) * 0.6) + "px"; // CSSOM : permis par la CSP
      tc.appendChild(barre); tc.appendChild(document.createTextNode(nombre(p.cpu, p.cpu < 10 ? 1 : 0) + " %"));
      var tm = cellule(tr, "", "n");
      var bm = document.createElement("i"); bm.className = "barre-mini m";
      bm.style.width = Math.round(60 * p.mem / maxMem) + "px";
      tm.appendChild(bm); tm.appendChild(document.createTextNode(octets(p.mem)));
      cellule(tr, p.groupe || "—", "col-groupe");
      corps.appendChild(tr);
    });
  }
  function afficher() {
    var d = points[points.length - 1];
    if (!d) { return; }
    // La charge est sur la ligne du bas (« Charge par cœur ») : pas ici aussi.
    poser("cpu", pct(d.cpu), d.coeurs ? mettre(T("%d cœurs"), d.coeurs) : "", classeSeuil("cpu", d.cpu));
    var pm = memPct(d);
    poser("mem", pct(pm), octets(d.mem_utilisee) + " / " + octets(d.mem_totale), classeSeuil("mem", pm));
    poser("net", "↓ " + debit(d.net_recu), "↑ " + debit(d.net_envoye));
    poser("disque", mettre(T("lu %s"), debit(d.disque_lu)), mettre(T("écrit %s"), debit(d.disque_ecrit)));
    if (d.coeurs) { poser("charge", nombre(d.charge / d.coeurs, 2), null); }
    for (var cle in CASES) { tracer(cle); }
    processus(d.processus);
  }
  function texteEtat() {
    if (arret) { return; }
    // Le point rouge dit déjà « direct » : pas de redite à côté du titre
    // « En ce moment » (retour du 20/11).
    if (!points.length && repriseFin > Date.now()) {
      etat.textContent = mettre(T("serveur redémarré il y a peu : l'agent reprend le direct d'ici %s au plus"), duree(repriseFin - Date.now()));
      return;
    }
    etat.textContent = points.length ? mettre(T("une valeur par seconde · depuis %s"), duree(Date.now() - ouvertLe)) : T("connexion à l'agent…");
  }
  // garder : relevés des 2 dernières minutes (heure de l'agent).
  function garder() {
    if (!points.length) { return; }
    var fin = points[points.length - 1].t;
    while (points.length > MAXP || (points.length && fin - points[0].t > FENETRE)) { points.shift(); }
  }
  function ouvrir() {
    if (src) { return; }
    arret = "";
    bloc.classList.remove("arrete");
    ouvertLe = Date.now();
    src = new EventSource(url);
    src.addEventListener("debut", function (e) {
      var deb = {};
      try { deb = JSON.parse(e.data) || {}; } catch (x) { deb = {}; }
      points = deb.points || [];
      repriseFin = deb.reprise > 0 ? Date.now() + deb.reprise * 1000 : 0;
      garder(); afficher(); texteEtat();
      bPause.hidden = false; bReprendre.hidden = true;
    });
    src.addEventListener("point", function (e) {
      try { points.push(JSON.parse(e.data)); } catch (x) { return; }
      garder();
      bloc.classList.add("recu");
      afficher(); texteEtat();
    });
    src.addEventListener("fin", function (e) {
      // « session » : session fermée ou compte désactivé (revue du 28/11).
      var r = ""; try { r = JSON.parse(e.data).raison; } catch (x) { r = ""; }
      fermer(r === "session" ? T("session fermée : recharger la page") : T("15 min de direct : arrêté pour ne pas l'oublier"));
    });
    src.onerror = function () {
      // Flux refusé (agent trop ancien, trop de pages) ou serveur coupé :
      // EventSource réessaie seul ; on arrête après un échec franc.
      if (src && src.readyState === 2) { fermer(T("direct indisponible pour le moment")); }
    };
  }
  function fermer(raison) {
    if (src) { src.close(); src = null; }
    arret = raison || "";
    bloc.classList.add("arrete");
    bloc.classList.remove("recu");
    if (arret) { etat.textContent = arret; }
    bPause.hidden = true;
    bReprendre.hidden = !arret;
  }
  // Visible = page affichée et bloc affiché (onglet « Vue d'ensemble »).
  function visible() { return !document.hidden && bloc.offsetParent !== null; }
  function verifier() {
    if (arret) { return; }
    if (visible()) {
      cacheLe = 0;
      ouvrir();
    } else if (src) {
      if (!cacheLe) { cacheLe = Date.now(); }
      if (Date.now() - cacheLe > 30000) { fermer(""); }
    }
  }
  bPause.addEventListener("click", function () { fermer(T("en pause")); bReprendre.textContent = "▶ " + T("Reprendre"); });
  bReprendre.addEventListener("click", function () { bReprendre.textContent = "▶ " + T("Continuer en direct"); ouvrir(); });
  document.addEventListener("visibilitychange", verifier);
  setInterval(verifier, 2000);
  setInterval(texteEtat, 1000);
  verifier();
})();

// Logs : une ligne sur deux légèrement teintée (retour du 20/11 : « on ne
// voit pas bien la séparation »). Seules les lignes visibles comptent
// (repli des semblables, filtres, lignes du direct) : recalculé quand le
// tableau change.
(function () {
  var t = document.querySelector("[data-logs-table]");
  if (!t || !t.tBodies[0]) { return; }
  var prevu = false;
  function rayer() {
    prevu = false;
    var n = 0;
    t.querySelectorAll("tr.logs-ligne-log").forEach(function (tr) {
      if (tr.offsetParent === null) { return; } // ligne cachée
      var pair = n++ % 2 === 1;
      if (tr.classList.contains("pair") !== pair) { tr.classList.toggle("pair", pair); }
    });
  }
  function plusTard() {
    if (!prevu) { prevu = true; window.requestAnimationFrame(rayer); }
  }
  new MutationObserver(function (ms) {
    // Nos propres changements de « pair » ne relancent pas le calcul.
    if (ms.every(function (m) { return m.type === "attributes" && m.attributeName === "class" && m.target.tagName === "TR" && m.oldValue !== null &&
      m.oldValue.replace(/\bpair\b/, "").trim() === m.target.className.replace(/\bpair\b/, "").trim(); })) { return; }
    plusTard();
  }).observe(t, { subtree: true, childList: true, attributes: true, attributeFilter: ["class", "hidden"], attributeOldValue: true });
  rayer();
})();

// Conservation des données (retour du 21/11, maquette validée) : la
// prévision de chaque carte et le total du disque se recalculent pendant la
// saisie ; l'avertissement « données supprimées » n'apparaît que si une
// durée ou un plafond baisse (le serveur exige toujours la confirmation et
// le code pour une baisse). Même calcul que conservation_vue.go.
(function () {
  "use strict";
  var f = document.querySelector("[data-cons]");
  document.querySelectorAll("[data-largeur]").forEach(function (i) {
    var p = parseFloat(i.getAttribute("data-largeur")) || 0;
    i.style.width = (p > 0 ? Math.max(p, 0.6) : 0) + "%"; // CSSOM : permis par la CSP
  });
  if (!f) { return; }
  var GO = 1073741824, disque = document.querySelector("[data-cons-disque]");
  // Interface en anglais (SPEC § 159) : point décimal, « GB », « 30 d ».
  var EN = document.documentElement.lang === "en";
  function virgule(s) { return EN ? s : s.replace(".", ","); }
  function taille(n) {
    if (n >= GO) { return virgule((n / GO).toFixed(1)) + (EN ? " GB" : " Go"); }
    if (n >= 1048576) { return virgule((n / 1048576).toFixed(1)) + (EN ? " MB" : " Mo"); }
    if (n >= 1024) { return Math.round(n / 1024) + (EN ? " kB" : " Ko"); }
    return n <= 0 ? "0" : Math.round(n) + (EN ? " bytes" : " octets");
  }
  function texteSec(sel, sec) {
    for (var i = 0; i < sel.options.length; i++) {
      if (parseInt(sel.options[i].getAttribute("data-sec"), 10) === sec) { return sel.options[i].textContent.replace(/ \([^)]*\)$/, ""); } // sans « (réglage actuel) »
    }
    return Math.round(sec / 86400) + (EN ? " d" : " j");
  }
  function secChoisie(sel) { return parseInt(sel.options[sel.selectedIndex].getAttribute("data-sec"), 10) || 0; }
  function nombre(attr, el) { return parseFloat(el.getAttribute(attr)) || 0; }
  function calculer() {
    var total = disque ? nombre("data-base", disque) : 0, baisses = [];
    f.querySelectorAll("[data-cons-carte]").forEach(function (k) {
      var titre = k.querySelector("h3").textContent;
      if (k.getAttribute("data-cons-carte") === "historique") {
        k.querySelectorAll("select[data-cons-duree]").forEach(function (sel) {
          var cle = sel.getAttribute("data-cons-duree"), avant = nombre("data-actuel-" + cle, k), sec = secChoisie(sel);
          if (sec < avant) {
            baisses.push(mettre(T("%s : %s → %s (plus ancien que %s supprimé)"), cle === "audit" ? T("Journal d'audit") : T("Alertes résolues et envois"),
              texteSec(sel, avant), texteSec(sel, sec), texteSec(sel, sec)));
          }
        });
        return;
      }
      var sel = k.querySelector("[data-cons-duree]"), champ = k.querySelector("[data-cons-plafond]"), prev = k.querySelector("[data-cons-prev]");
      var pj = nombre("data-par-jour", k), occupe = nombre("data-occupe", k), avantSec = nombre("data-actuel-sec", k), avantPl = nombre("data-actuel-plafond", k);
      var sec = secChoisie(sel), go = parseFloat((champ.value || "0").replace(",", ".")), pl = isNaN(go) || go < 0 ? 0 : Math.round(go * GO);
      var jours = sec / 86400, brut = pj * jours, prevu = brut, texte;
      if (pj <= 0) {
        prevu = occupe;
        texte = T("Prévu : pas encore mesuré (moins d'une heure de données)");
      } else if (pl > 0 && brut > pl) {
        prevu = pl;
        texte = mettre(T("Prévu : %s (%s × %s = %s, limité par le plafond : ~%d j gardés)"), taille(pl), texteSec(sel, sec), taille(pj), taille(brut), Math.floor(pl / pj));
      } else {
        texte = mettre(T("Prévu : %s (%s × %s)"), taille(brut), texteSec(sel, sec), taille(pj));
      }
      prev.textContent = texte;
      prev.classList.toggle("limite", pj > 0 && pl > 0 && brut > pl);
      total += Math.max(prevu, occupe);
      if (sec < avantSec) {
        baisses.push(mettre(T("%s : %s → %s (plus ancien que %s supprimé)"), titre, texteSec(sel, avantSec), texteSec(sel, sec), texteSec(sel, sec)));
      }
      if (pl > 0 && (avantPl === 0 || pl < avantPl)) {
        baisses.push(mettre(T("Plafond %s : %s → %s (le plus ancien au-delà supprimé)"), titre.toLowerCase(), avantPl ? taille(avantPl) : T("aucun"), taille(pl)));
      }
    });
    if (disque) {
      var t = disque.querySelector("[data-cons-prevu-total]"), etat = disque.querySelector("[data-cons-etat]");
      if (t) { t.textContent = taille(total); }
      var reste = nombre("data-libre", disque) - (total - nombre("data-mirador", disque)), tot = nombre("data-total", disque);
      if (etat && tot > 0) {
        var c = reste < 0 ? ["erreur", T("Pas assez de place")] : reste < Math.max(2 * GO, tot / 20) ? ["attention", T("Peu de place")] : ["ok", T("Assez de place")];
        etat.className = "pastille " + c[0];
        etat.textContent = c[1];
      }
    }
    var bloc = f.querySelector("[data-cons-baisse]"), txt = f.querySelector("[data-cons-baisse-texte]");
    bloc.hidden = baisses.length === 0;
    if (!baisses.length) {
      f.querySelector("[data-cons-confirmer]").checked = false;
      return;
    }
    txt.textContent = "";
    var ul = document.createElement("ul");
    baisses.forEach(function (b) { var li = document.createElement("li"); li.textContent = b; ul.appendChild(li); });
    var p = document.createElement("span");
    p.textContent = T("Ces données seront supprimées 5 min après l'enregistrement (annulable d'ici là) :");
    txt.appendChild(p);
    txt.appendChild(ul);
  }
  f.addEventListener("input", calculer);
  f.addEventListener("change", calculer);
  calculer();
})();

// Page Machines (SPEC § 120) : présentation en tuiles ou en tableau, choix
// gardé par le navigateur. Sans JavaScript : les tuiles.
(function () {
  var zone = document.querySelector("[data-affichage-machines]");
  var bascule = document.querySelector("[data-bascule-machines]");
  if (!zone || !bascule) { return; }
  var cle = "mirador.machines.affichage";
  function choisir(v, garder) {
    if (v !== "tableau") { v = "tuiles"; }
    zone.setAttribute("data-affichage-machines", v);
    bascule.querySelectorAll("button[data-affichage]").forEach(function (b) {
      var oui = b.getAttribute("data-affichage") === v;
      b.classList.toggle("actif", oui);
      b.setAttribute("aria-pressed", oui ? "true" : "false");
    });
    if (garder) { try { window.localStorage.setItem(cle, v); } catch (e) { /* rien */ } }
  }
  var lu = null;
  try { lu = window.localStorage.getItem(cle); } catch (e) { /* rien */ }
  choisir(lu, false);
  bascule.hidden = false;
  bascule.addEventListener("click", function (e) {
    var b = e.target.closest("button[data-affichage]");
    if (b) { choisir(b.getAttribute("data-affichage"), true); }
  });
})();

// Santé de mirador (SPEC § 121) : filtres des lignes (Tous, À regarder,
// Root, Serveur, LAN) ; sur téléphone, une carte repliée s'ouvre au toucher.
(function () {
  "use strict";
  document.querySelectorAll("[data-deplier-sante]").forEach(function (b) {
    b.addEventListener("click", function () { b.closest("[data-carte-sante]").classList.add("ouverte"); });
  });
  var barre = document.querySelector("[data-filtres-sante]");
  if (!barre) { return; }
  barre.addEventListener("click", function (e) {
    var b = e.target.closest("button[data-filtre]");
    if (!b) { return; }
    var f = b.getAttribute("data-filtre");
    barre.querySelectorAll("button[data-filtre]").forEach(function (x) {
      x.classList.toggle("actif", x === b);
      x.setAttribute("aria-pressed", x === b ? "true" : "false");
    });
    document.querySelectorAll("[data-carte-sante]").forEach(function (k) {
      var vus = 0;
      k.querySelectorAll(".liste-sante .l").forEach(function (l) {
        var g = " " + (l.getAttribute("data-groupes") || "") + " ";
        if (f === "" || g.indexOf(" " + f + " ") >= 0) { l.removeAttribute("data-onglet-cache"); vus++; }
        else { l.setAttribute("data-onglet-cache", ""); }
      });
      if (vus) { k.removeAttribute("data-vide"); } else { k.setAttribute("data-vide", ""); }
      k.classList.toggle("filtree", f !== "");
    });
  });
})();

// Applications (SPEC § 122) : éditeur sans syntaxe. Recherche dans les
// éléments, un élément coché passe dans « Éléments choisis », la machine
// qui héberge un conteneur choisi est cochée d'office, « clé » coche
// l'élément. Sans JavaScript : tout reste dans la liste, le formulaire marche.
(function () {
  "use strict";
  var form = document.querySelector("[data-editeur-app]");
  if (!form) { return; }
  var choix = form.querySelector("[data-choix-app]");
  var choisis = form.querySelector("[data-choisis-app]");
  var cherche = form.querySelector("[data-chercher-app]");
  function titres() {
    // Un titre de groupe n'est visible que si une ligne visible le suit.
    var h = null, vu = false;
    Array.prototype.forEach.call(choix.children, function (x) {
      if (x.tagName === "H3") { if (h) { h.hidden = !vu; } h = x; vu = false; }
      else if (x.hasAttribute("data-cand-app") && !x.hidden) { vu = true; }
    });
    if (h) { h.hidden = !vu; }
  }
  function filtrer() {
    var t = (cherche && cherche.value || "").toLowerCase().trim();
    var vus = 0;
    choix.querySelectorAll("[data-cand-app]").forEach(function (l) {
      l.hidden = t !== "" && (l.getAttribute("data-texte") || "").toLowerCase().indexOf(t) < 0;
      if (!l.hidden) { vus++; }
    });
    var aucun = choix.querySelector("[data-aucun-app]");
    if (aucun) { aucun.hidden = vus > 0; }
    titres();
  }
  function placer(l) {
    var el = l.querySelector('input[name="el"]');
    if (el.checked && l.parentNode !== choisis) { choisis.appendChild(l); l.hidden = false; }
    else if (!el.checked && l.parentNode === choisis) {
      // Retour dans son groupe (après le titre de sa sorte).
      var s = l.getAttribute("data-sorte"), apres = null;
      choix.querySelectorAll("[data-cand-app]").forEach(function (x) { if (x.getAttribute("data-sorte") === s) { apres = x; } });
      if (apres) { apres.after(l); } else { choix.appendChild(l); }
      filtrer();
    }
  }
  form.addEventListener("change", function (e) {
    var l = e.target.closest("[data-cand-app]");
    if (!l) { return; }
    var el = l.querySelector('input[name="el"]'), cle = l.querySelector('input[name="cle"]');
    if (e.target === cle && cle.checked) { el.checked = true; }
    if (e.target === el && !el.checked) { cle.checked = false; }
    placer(l);
    // Conteneur choisi : sa machine aussi (choix du 23/11).
    var hote = l.getAttribute("data-hote");
    if (el.checked && l.getAttribute("data-sorte") === "conteneur" && hote) {
      var m = form.querySelector('input[name="el"][value="machine|' + hote.replace(/["\\]/g, "") + '"]');
      if (m && !m.checked) { m.checked = true; placer(m.closest("[data-cand-app]")); }
    }
  });
  if (cherche) { cherche.addEventListener("input", filtrer); }
  filtrer();
})();

// Conteneurs (SPEC § 123) : recherche, filtres (Tous, Problèmes, Arrêtés,
// Sans test de santé), vue « Par projet » ou « Liste » retenue dans le
// navigateur, « voir » des conteneurs sains repliés d'un projet.
(function () {
  "use strict";
  var barre = document.querySelector("[data-filtres-ct]");
  if (!barre) { return; }
  var champ = barre.querySelector("[data-chercher-ct]");
  var filtre = barre.getAttribute("data-filtre-depart") || "";
  function appliquer() {
    var mots = (champ.value || "").toLowerCase().trim();
    var actif = filtre !== "" || mots !== "";
    var vus = 0;
    document.querySelectorAll("tr[data-ct]").forEach(function (tr) {
      var f = " " + (tr.getAttribute("data-filtres") || "") + " ";
      var ok = (filtre === "" || f.indexOf(" " + filtre + " ") >= 0) &&
        (mots === "" || (tr.getAttribute("data-texte") || "").indexOf(mots) >= 0);
      if (ok) { tr.removeAttribute("data-onglet-cache"); } else { tr.setAttribute("data-onglet-cache", ""); }
      if (tr.hasAttribute("data-en-trop")) {
        var g = tr.closest("[data-groupe-ct]");
        tr.hidden = !actif && !(g && g.classList.contains("deplie"));
      }
      if (ok && tr.closest("[data-vue-ct]") && !tr.closest("[data-vue-ct]").hidden) { vus++; }
    });
    document.querySelectorAll("[data-groupe-ct]").forEach(function (g) {
      g.hidden = g.querySelectorAll("tr[data-ct]:not([data-onglet-cache])").length === 0;
      var v = g.querySelector("[data-voir-ct]");
      if (v) { v.hidden = actif || g.classList.contains("deplie"); }
    });
    var aucun = document.querySelector("[data-aucun-ct]");
    if (aucun) { aucun.hidden = vus > 0; }
  }
  barre.addEventListener("click", function (e) {
    var b = e.target.closest("button[data-filtre]");
    if (!b) { return; }
    filtre = b.getAttribute("data-filtre");
    barre.querySelectorAll("button[data-filtre]").forEach(function (x) {
      x.classList.toggle("actif", x === b);
      x.setAttribute("aria-pressed", x === b ? "true" : "false");
    });
    appliquer();
  });
  champ.addEventListener("input", appliquer);
  document.querySelectorAll("[data-voir-ct]").forEach(function (b) {
    b.addEventListener("click", function () { b.closest("[data-groupe-ct]").classList.add("deplie"); appliquer(); });
  });
  // Vue Par projet / Liste. Une seule est construite par le serveur (SPEC
  // § 141) : celle de l'adresse (« ?vue= »), sinon celle retenue par le
  // compte (SPEC § 182). L'autre se demande à la page, qui retient le choix.
  var choix = barre.querySelector("[data-vue-ct-choix]");
  choix.hidden = false;
  choix.addEventListener("click", function (e) {
    var b = e.target.closest("button[data-vue]");
    if (!b) { return; }
    var v = b.getAttribute("data-vue") === "liste" ? "liste" : "projet";
    if (document.querySelector('[data-vue-ct="' + v + '"]')) { return; } // déjà affichée
    var u = new URL(window.location.href);
    u.searchParams.set("vue", v);
    window.location.assign(u.toString());
  });
  appliquer();
})();

// Tableaux favoris (maquette du 26/11) : étoile sur chaque carte, retenue par
// ce navigateur ; les favoris passent en tête de la liste.
(function () {
  var liste = document.querySelector("[data-favoris-tableaux]");
  if (!liste) { return; }
  var cle = "mirador-tableaux-favoris";
  function lire() { try { var v = JSON.parse(window.localStorage.getItem(cle) || "[]"); return Array.isArray(v) ? v : []; } catch (e) { return []; } }
  function ranger() {
    var fav = lire();
    var cartes = Array.prototype.slice.call(liste.querySelectorAll("[data-tableau]"));
    cartes.forEach(function (c) {
      var oui = fav.indexOf(c.getAttribute("data-tableau")) >= 0;
      var b = c.querySelector("[data-etoile]");
      if (b) { b.setAttribute("aria-pressed", oui ? "true" : "false"); }
    });
    cartes.filter(function (c) { return fav.indexOf(c.getAttribute("data-tableau")) >= 0; }).reverse()
      .forEach(function (c) { liste.insertBefore(c, liste.firstChild); });
  }
  liste.addEventListener("click", function (ev) {
    var b = ev.target.closest ? ev.target.closest("[data-etoile]") : null;
    if (!b) { return; }
    var nom = b.closest("[data-tableau]").getAttribute("data-tableau"), fav = lire(), i = fav.indexOf(nom);
    if (i >= 0) { fav.splice(i, 1); } else { fav.push(nom); }
    try { window.localStorage.setItem(cle, JSON.stringify(fav.slice(-50))); } catch (e) { /* stockage refusé */ }
    ranger();
  });
  ranger();
})();

// Flux bloqués en direct (SPEC § 135) : le serveur pousse les blocages
// (text/event-stream) ; fil des derniers blocages, point et trait sur la
// carte, point qui parcourt « Mon réseau ». Texte posé avec textContent.
(function () {
  var page = document.querySelector('[data-flux-direct]');
  if (!page || !window.EventSource) return;
  var NS = 'http://www.w3.org/2000/svg';
  var fil = page.querySelector('[data-flux-fil]');
  var carte = page.querySelector('[data-flux-carte]');
  var traits = page.querySelector('[data-flux-traits]');
  var sankey = page.querySelector('[data-flux-sankey]');
  var points = page.querySelector('[data-flux-points]');
  var etat = page.querySelector('[data-flux-etat]');
  var pauseBtn = page.querySelector('[data-flux-pause]');
  var enPause = false;
  var centres = {};
  try { centres = JSON.parse(carte ? carte.getAttribute('data-centres') : '{}') || {}; } catch (e) { centres = {}; }
  var maison = (carte ? carte.getAttribute('data-maison') : '0,0').split(',').map(Number);
  var actifs = {}; // pays → éléments dessinés (un seul jeu par pays)
  var MAX_FIL = 6, VIE = 10000;

  function el(nom, attrs, parent) {
    var e = document.createElementNS(NS, nom);
    for (var k in attrs) e.setAttribute(k, attrs[k]);
    if (parent) parent.appendChild(e);
    return e;
  }
  function voyage(parent, chemin, duree, debut) {
    var c = el('circle', { r: 3.5, 'class': 'voyageur' }, parent);
    var a = el('animateMotion', { dur: duree, begin: debut || 'indefinite', fill: 'freeze', path: chemin }, c);
    try { a.beginElement(); } catch (e) { /* ancien navigateur : point immobile */ }
    setTimeout(function () { c.remove(); }, 2600);
  }
  function surCarte(ev) {
    if (!carte || !traits || !ev.pays || !centres[ev.pays]) return;
    var p = centres[ev.pays], x = p[0], y = p[1];
    var mx = (x + maison[0]) / 2, my = Math.min(y, maison[1]) - Math.abs(x - maison[0]) * 0.25 - 12;
    // Entrant : du pays vers vos pare-feu ; sortant : de vos pare-feu vers le pays.
    var d = page.getAttribute('data-flux-sens') === 'sortant'
      ? 'M' + maison[0] + ' ' + maison[1] + ' Q' + mx + ' ' + my + ' ' + x + ' ' + y
      : 'M' + x + ' ' + y + ' Q' + mx + ' ' + my + ' ' + maison[0] + ' ' + maison[1];
    var deja = actifs[ev.pays];
    if (deja) { clearTimeout(deja.minuteur); deja.g.classList.remove('eteint'); }
    else {
      var g = el('g', {}, traits);
      el('path', { d: d, 'class': 'trait' }, g);
      el('circle', { cx: x, cy: y, r: 11, 'class': 'halo' }, g);
      el('circle', { cx: x, cy: y, r: 4.5, 'class': 'source' }, g);
      deja = actifs[ev.pays] = { g: g };
    }
    voyage(deja.g, d, '1.2s');
    deja.minuteur = setTimeout(function () {
      deja.g.classList.add('eteint');
      setTimeout(function () { if (actifs[ev.pays] === deja) { deja.g.remove(); delete actifs[ev.pays]; } }, 1600);
    }, VIE);
  }
  function ruban(a, b) {
    var cands = [[a, b], ['autres', b], [a, 'autres'], ['autres', 'autres']];
    for (var i = 0; i < cands.length; i++) {
      var r = sankey.querySelector('path.ruban[data-a="' + CSS.escape(cands[i][0]) + '"][data-b="' + CSS.escape(cands[i][1]) + '"]');
      if (r) return r;
    }
    return null;
  }
  function surReseau(ev) {
    if (!sankey || !points) return;
    var r1 = ruban(ev.pays, ev.pf), r2 = ruban(ev.pf, ev.port);
    if (r1) voyage(points, r1.getAttribute('data-centre'), '1s');
    if (r2) setTimeout(function () { voyage(points, r2.getAttribute('data-centre'), '1s'); }, 1000);
  }
  function ligne(ev) {
    // Une ligne compacte : heure, drapeau, adresse, ×n, → pare-feu, port, service.
    var li = document.createElement('li');
    li.className = 'evt neuf';
    function morceau(tag, classe, texte) {
      var e = document.createElement(tag);
      if (classe) e.className = classe;
      e.textContent = texte;
      li.appendChild(e);
    }
    morceau('span', 'h', ev.heure);
    morceau('span', 'd', ev.drapeau || '');
    morceau('code', '', ev.ip);
    morceau('small', '', ev.n > 1 ? '×' + ev.n : '');
    morceau('span', 'fl', '→');
    morceau('b', '', ev.pf);
    morceau('span', 'port', ev.port);
    morceau('small', 'svc', ev.service || '');
    setTimeout(function () { li.classList.remove('neuf'); }, 5000);
    return li;
  }
  if (pauseBtn) pauseBtn.addEventListener('click', function () {
    enPause = !enPause;
    pauseBtn.textContent = enPause ? "▶ " + T("reprendre") : "❚❚ " + T("pause");
  });
  // Flux mis en pause quand personne ne regarde (onglet caché plus de
  // 30 s : il occupe une des places du serveur), repris au retour, comme
  // les autres directs — SPEC § 182 (revue de l'interface du 10/12).
  var source = null, fini = false, cacheLe = 0;
  function ouvrir() {
    if (source || fini) return;
    source = new EventSource(page.getAttribute('data-flux-direct'));
    source.addEventListener('open', function () { if (etat) etat.classList.remove('coupe'); });
    source.addEventListener('error', function () { if (etat) etat.classList.add('coupe'); });
    source.addEventListener('fin', function (e) {
      fermer();
      fini = true;
      // « session » : session fermée ou compte désactivé (revue du 28/11).
      var r = ''; try { r = JSON.parse(e.data).raison; } catch (err) { r = ''; }
      var texte = r === 'session' ? T("Session fermée : recharger la page") : T("Direct arrêté (30 min) : recharger la page");
      if (etat) { etat.classList.add('coupe'); etat.lastChild.textContent = texte; }
    });
    source.addEventListener('minute', function (e) {
      try {
        var m = JSON.parse(e.data);
        var n = page.querySelector('[data-flux-minute]'); if (n) n.textContent = m.minute;
        var sp = page.querySelector('[data-flux-spark]'); if (sp && m.spark) sp.setAttribute('points', m.spark);
      } catch (err) { /* données illisibles : ignorées */ }
    });
    source.addEventListener('flux', function (e) {
      var evs;
      try { evs = JSON.parse(e.data); } catch (err) { return; }
      if (!Array.isArray(evs)) return;
      evs.slice(-30).forEach(function (ev) {
        if (!enPause && fil) {
          var vide = page.querySelector('[data-flux-fil-vide]'); if (vide) vide.remove();
          fil.insertBefore(ligne(ev), fil.firstChild);
          while (fil.children.length > MAX_FIL) fil.lastChild.remove();
        }
        surCarte(ev);
        surReseau(ev);
      });
    });
  }
  function fermer() {
    if (source) { source.close(); source = null; }
  }
  function verifier() {
    if (fini) return;
    if (!document.hidden) {
      cacheLe = 0;
      ouvrir();
    } else if (source) {
      if (!cacheLe) cacheLe = Date.now();
      if (Date.now() - cacheLe > 30000) fermer();
    }
  }
  document.addEventListener('visibilitychange', verifier);
  setInterval(verifier, 2000);
  // Retour arrière (page gardée en mémoire par le navigateur) : flux rouvert.
  window.addEventListener('pageshow', verifier);
  window.addEventListener('pagehide', fermer);
  verifier();
})();

// « Mon réseau » (SPEC § 138) : au survol d'un bloc ou d'un lien, ses
// chemins ressortent et les autres s'atténuent.
(function () {
  var svg = document.querySelector('[data-flux-sankey]');
  if (!svg) return;
  var rubans = svg.querySelectorAll('path.ruban');
  function eteindre() {
    svg.classList.remove('focus');
    rubans.forEach(function (r) { r.classList.remove('fort'); });
  }
  function allumer(test) {
    svg.classList.add('focus');
    rubans.forEach(function (r) { r.classList.toggle('fort', test(r)); });
  }
  svg.addEventListener('mouseover', function (e) {
    var r = e.target.closest('path.ruban');
    if (r) { allumer(function (x) { return x === r; }); return; }
    var n = e.target.closest('g.noeud[data-cle]');
    if (n) {
      var cle = n.getAttribute('data-cle');
      allumer(function (x) { return x.getAttribute('data-a') === cle || x.getAttribute('data-b') === cle; });
      return;
    }
    eteindre();
  });
  svg.addEventListener('mouseleave', eteindre);
})();

// Choix d'un pare-feu (SPEC § 140) : la pastille choisie est rendue visible
// dans la barre qui défile (téléphone, parc de plus de 8 pare-feu).
(function () {
  var actif = document.querySelector('.flux-choix-pf .choix.actif');
  var barre = actif && actif.parentElement;
  if (!barre || barre.scrollWidth <= barre.clientWidth) return;
  barre.scrollLeft = Math.max(0, actif.offsetLeft - barre.offsetLeft - 16);
})();

// Machines, actions de masse (SPEC § 141) : compte des machines cochées,
// case « tout cocher » d'un bloc. Sans JavaScript, la barre marche aussi.
(function () {
  var barre = document.querySelector('[data-barre-masse]');
  if (!barre) return;
  var nombre = barre.querySelector('[data-masse-nombre]');
  function compter() {
    var n = document.querySelectorAll('input[data-masse]:checked').length;
    nombre.textContent = n ? mettre(n > 1 ? T("%d machines cochées") : T("%d machine cochée"), n) : T("Cocher des machines (présentation « Tableau »)");
    barre.classList.toggle('active', n > 0);
  }
  document.addEventListener('change', function (e) {
    var t = e.target;
    if (t.matches && t.matches('input[data-masse-tout]')) {
      var table = t.closest('table');
      table.querySelectorAll('input[data-masse]').forEach(function (c) { c.checked = t.checked; });
    }
    if (t.matches && t.matches('input[data-masse], input[data-masse-tout]')) compter();
  });
  compter();
})();

// Bande passante, période 15 min (maquette du 30/11) : « dernière il y a
// N s » et petite barre jusqu'au prochain rechargement du corps de la page
// (data-rafraichir : seulement quand l'onglet est visible).
(function () {
  var b = document.querySelector("[data-bp-auto]");
  if (!b) { return; }
  var periode = parseInt(b.getAttribute("data-bp-auto"), 10) || 30;
  var ilya = b.querySelector("[data-bp-il-y-a]"), barre = b.querySelector("[data-bp-progres]");
  var derniere = Date.now();
  function tic() {
    if (document.hidden) { return; }
    var s = Math.max(0, Math.floor((Date.now() - derniere) / 1000));
    ilya.textContent = s < 60 ? s + " s" : Math.floor(s / 60) + " min";
    barre.style.width = Math.min(100, 100 * s / periode) + "%"; // CSSOM : permis par la CSP
  }
  document.addEventListener("mirador:fragment", function () { derniere = Date.now(); tic(); });
  setInterval(tic, 1000);
  tic();
})();

// Bande passante « ● En direct » (maquette du 30/11) : un seul flux pour la
// page (EventSource) ; chaque seconde, reçu et envoyé de chaque machine
// suivie. La page garde les 60 dernières secondes et dessine des courbes en
// miroir (reçu au-dessus, envoyé en dessous), à la MÊME échelle pour toutes
// les lignes (le plus grand des 60 s parmi les machines suivies), en racine
// carrée pour que les petites restent visibles. Lignes retriées chaque
// seconde. Pause, arrêt 30 s après que la page est cachée, coupure du
// serveur à 15 min (« Continuer en direct »). Noms et valeurs posés avec
// textContent : rien de ce qui arrive n'est lu comme du HTML.
(function () {
  var bloc = document.querySelector("[data-bpd]");
  if (!bloc) { return; }
  var corps = bloc.querySelector("[data-bpd-corps]");
  var form = document.querySelector("[data-bpd-filtres]");
  var MAXEP = 10;

  // Épingles : gardées dans l'adresse de la page (epingles=a,b ; 10 au plus).
  function epingles() {
    var p = new URLSearchParams(window.location.search).get("epingles");
    return p ? p.split(",").filter(function (x) { return x; }) : [];
  }
  function poserEpingles(l) {
    var p = new URLSearchParams(window.location.search);
    if (l.length) { p.set("epingles", l.join(",")); } else { p.delete("epingles"); }
    var q = p.toString();
    window.history.replaceState(null, "", window.location.pathname + (q ? "?" + q : ""));
    // Liens des périodes et formulaire des filtres : les épingles suivent.
    document.querySelectorAll(".bp-choix nav a").forEach(function (a) {
      var u = new URL(a.href, window.location.href);
      if (l.length) { u.searchParams.set("epingles", l.join(",")); } else { u.searchParams.delete("epingles"); }
      a.href = u.pathname + u.search;
    });
    if (form) {
      var champ = form.querySelector("[data-bpd-champ-epingles]"), nb = form.querySelector("[data-bpd-nb-epingles]");
      if (champ) { champ.value = l.join(","); champ.disabled = !l.length; }
      if (nb) { nb.textContent = l.length; }
    }
  }
  if (corps) {
    corps.addEventListener("click", function (e) {
      var b = e.target.closest("[data-bpd-epingle]");
      if (!b) { return; }
      var nom = b.getAttribute("data-bpd-epingle"), l = epingles(), i = l.indexOf(nom);
      if (i >= 0) {
        l.splice(i, 1);
      } else if (l.length >= MAXEP) {
        b.title = T("10 machines épinglées au plus");
        return;
      } else {
        l.push(nom);
      }
      b.setAttribute("aria-pressed", i < 0 ? "true" : "false");
      poserEpingles(l);
    });
  }

  var url = bloc.getAttribute("data-bpd");
  if (!url || !window.EventSource || !corps) { return; }
  var bandeau = bloc.querySelector(".bpd-bandeau"), etat = bloc.querySelector("[data-bpd-etat]"), titre = bloc.querySelector("[data-bpd-titre]");
  var bPause = bloc.querySelector("[data-bpd-pause]"), bReprendre = bloc.querySelector("[data-bpd-reprendre]");
  var maxS = parseInt(bloc.getAttribute("data-max"), 10) || 900;
  var N = 60, W = 280, H = 44, MI = H / 2, SVG = "http://www.w3.org/2000/svg";
  var lignes = {}, suivies = [], src = null, ouvertLe = 0, arret = "", cacheLe = 0, recu = false;
  corps.querySelectorAll("tr[data-bpd-machine]").forEach(function (tr) {
    if (tr.classList.contains("bpd-ancien")) { return; }
    lignes[tr.getAttribute("data-bpd-machine")] = { tr: tr, serie: [], manque: 0, actuel: null };
  });

  // Interface en anglais (SPEC § 159) : nombres à l'anglaise.
  var EN = document.documentElement.lang === "en";
  function nombre(v, d) { return v.toLocaleString(EN ? "en-US" : "fr-FR", { maximumFractionDigits: d, minimumFractionDigits: d }); }
  // debit : octets/s → Mbit/s (maquette) ; kbit/s en dessous de 0,1 Mbit/s,
  // Gbit/s au-dessus de 1 000 Mbit/s.
  function debit(o) {
    var m = o * 8 / 1e6;
    if (m >= 1000) { return nombre(m / 1000, 1) + " Gbit/s"; }
    if (m >= 0.1 || m === 0) { return nombre(m, m >= 10 || m === 0 ? 0 : 1) + " Mbit/s"; }
    return nombre(m * 1000, m * 1000 >= 10 ? 0 : 1) + " kbit/s";
  }
  function duree(s) { s = Math.max(0, Math.round(s)); return Math.floor(s / 60) + " min " + (s % 60 < 10 ? "0" : "") + (s % 60) + " s"; }
  function el(nom, attrs, parent) {
    var e = document.createElementNS(SVG, nom);
    for (var k in attrs) { e.setAttribute(k, attrs[k]); }
    if (parent) { parent.appendChild(e); }
    return e;
  }
  // preparer : le cadre de la courbe d'une ligne (une fois).
  function preparer(L) {
    if (L.svg) { return; }
    var boite = L.tr.querySelector("[data-bpd-svg]");
    if (!boite) { return; }
    var svg = el("svg", { viewBox: "0 0 " + W + " " + H, preserveAspectRatio: "none", role: "img" });
    L.aireR = el("polygon", { "class": "aire recu", points: "" }, svg);
    L.aireE = el("polygon", { "class": "aire envoye", points: "" }, svg);
    el("line", { x1: 0, x2: W, y1: MI, y2: MI, "class": "mediane" }, svg);
    L.traitR = el("polyline", { "class": "trait recu", points: "" }, svg);
    L.traitE = el("polyline", { "class": "trait envoye", points: "" }, svg);
    boite.appendChild(svg);
    L.svg = svg;
  }
  // tracer : reçu au-dessus de la ligne médiane, envoyé en dessous.
  function tracer(L, max) {
    preparer(L);
    if (!L.svg) { return; }
    var debutS = N - L.serie.length, ptsR = [], ptsE = [];
    L.serie.forEach(function (p, i) {
      var x = ((debutS + i) * W / (N - 1)).toFixed(1);
      var r = p ? Math.sqrt(p[0] / max) * (MI - 2) : 0, e = p ? Math.sqrt(p[1] / max) * (MI - 2) : 0;
      ptsR.push(x + "," + (MI - r).toFixed(1));
      ptsE.push(x + "," + (MI + e).toFixed(1));
    });
    L.traitR.setAttribute("points", ptsR.join(" "));
    L.traitE.setAttribute("points", ptsE.join(" "));
    if (ptsR.length) {
      var x0 = ptsR[0].split(",")[0], x1 = ptsR[ptsR.length - 1].split(",")[0];
      L.aireR.setAttribute("points", x0 + "," + MI + " " + ptsR.join(" ") + " " + x1 + "," + MI);
      L.aireE.setAttribute("points", x0 + "," + MI + " " + ptsE.join(" ") + " " + x1 + "," + MI);
    }
  }
  function poser(tr, attr, texte) {
    var c = tr.querySelector("[" + attr + "]");
    if (c) { c.textContent = texte; }
  }
  function kpi(cle, texte) {
    var c = bloc.querySelector('[data-bpd-kpi="' + cle + '"]');
    if (c) { c.textContent = texte; }
  }
  // afficher : courbes, chiffres, parts, cartes du haut, puis nouvel ordre.
  function afficher() {
    var max = 1, totR = 0, totE = 0, tete = null, nomTete = "";
    suivies.forEach(function (n) {
      var L = lignes[n];
      L.serie.forEach(function (p) { if (p) { max = Math.max(max, p[0], p[1]); } });
      L.actuel = L.serie.length ? L.serie[L.serie.length - 1] : null;
      if (L.actuel) {
        totR += L.actuel[0]; totE += L.actuel[1];
        if (!tete || L.actuel[0] + L.actuel[1] > tete.actuel[0] + tete.actuel[1]) { tete = L; nomTete = n; }
      }
    });
    var tot = totR + totE;
    suivies.forEach(function (n) {
      var L = lignes[n], a = L.actuel;
      tracer(L, max);
      if (L.svg) { L.svg.setAttribute("aria-label", mettre(T("%s : %s"), n, a ? mettre(T("reçu %s, envoyé %s"), debit(a[0]), debit(a[1])) : T("pas de relevé"))); }
      poser(L.tr, "data-bpd-recu", a ? debit(a[0]) : "—");
      poser(L.tr, "data-bpd-envoye", a ? debit(a[1]) : "—");
      poser(L.tr, "data-bpd-part", a && tot > 0 ? Math.round(100 * (a[0] + a[1]) / tot) + " %" : "—");
    });
    kpi("recu", debit(totR));
    kpi("envoye", debit(totE));
    if (tete && tot > 0) {
      var c = bloc.querySelector('[data-bpd-kpi="tete"]');
      if (c && c.textContent !== nomTete) {
        var a = document.createElement("a");
        a.href = "/machines/" + encodeURIComponent(nomTete);
        a.textContent = nomTete;
        c.textContent = "";
        c.appendChild(a);
      }
      kpi("tete-texte", mettre(T("%d % du total suivi · %s"), Math.round(100 * (tete.actuel[0] + tete.actuel[1]) / tot), debit(tete.actuel[0] + tete.actuel[1])));
    }
    trier();
  }
  // trier : la plus gourmande en ce moment d'abord (agents sans direct en
  // bas) ; pas pendant qu'un bouton de la liste a le focus (il le perdrait).
  function trier() {
    if (corps.contains(document.activeElement)) { return; }
    var avant = Array.prototype.slice.call(corps.querySelectorAll("tr[data-bpd-machine]"));
    function total(tr) {
      var L = lignes[tr.getAttribute("data-bpd-machine")];
      if (!L) { return -2; }
      return L.actuel ? L.actuel[0] + L.actuel[1] : -1;
    }
    var trs = avant.slice();
    trs.sort(function (a, b) { return total(b) - total(a) || avant.indexOf(a) - avant.indexOf(b); });
    var change = trs.some(function (tr, i) { return tr !== avant[i]; });
    if (change) { trs.forEach(function (tr) { corps.appendChild(tr); }); }
    trs.forEach(function (tr, i) { poser(tr, "data-bpd-rang", String(i + 1)); });
  }
  function texteEtat() {
    if (arret || !etat || !src) { return; }
    var n = suivies.length || Object.keys(lignes).length;
    if (titre) { titre.textContent = T("En direct"); }
    etat.textContent = " · " + mettre(n > 1 ? T("%d machines suivies") : T("%d machine suivie"), n) + " · " +
      mettre(T("chaque seconde · s'arrête dans %s"), duree(maxS - (Date.now() - ouvertLe) / 1000));
  }
  // debut : machines du flux et relevés déjà en mémoire (60 s au plus),
  // rangés à leur seconde.
  function debut(d) {
    suivies = (d.machines || []).filter(function (n) { return lignes[n]; });
    suivies.forEach(function (n) {
      var L = lignes[n], s = [], h = (d.histo && d.histo[n]) || [], premier = -1;
      for (var k = 0; k < N; k++) { s.push(null); }
      h.forEach(function (p) {
        var k = N - 1 - Math.round((d.t - p[0]) / 1000);
        if (k >= 0 && k < N) { s[k] = [p[1], p[2]]; }
      });
      for (var j = 0; j < N && premier < 0; j++) { if (s[j]) { premier = j; } }
      L.serie = premier < 0 ? [] : s.slice(premier);
      L.manque = 0;
    });
    afficher();
  }
  // point : une seconde de plus ; une machine absente garde sa valeur 2 s
  // (relevé en retard), puis plus rien.
  function point(d) {
    var vals = {};
    (d.m || []).forEach(function (x) { vals[x[0]] = [x[1], x[2]]; });
    suivies.forEach(function (n) {
      var L = lignes[n], v = vals[n];
      if (v) {
        L.manque = 0;
      } else {
        L.manque++;
        v = L.manque <= 2 && L.serie.length ? L.serie[L.serie.length - 1] : null;
      }
      if (v || L.serie.length) { L.serie.push(v); }
      while (L.serie.length > N) { L.serie.shift(); }
    });
    afficher();
  }
  function ouvrir() {
    if (src) { return; }
    arret = "";
    bloc.classList.remove("arrete");
    if (bandeau) { bandeau.classList.remove("arrete"); }
    ouvertLe = Date.now();
    src = new EventSource(url);
    texteEtat();
    src.addEventListener("debut", function (e) {
      var d;
      try { d = JSON.parse(e.data); } catch (x) { return; }
      if (d.max) { maxS = d.max; }
      debut(d); texteEtat();
      bPause.hidden = false; bReprendre.hidden = true;
    });
    src.addEventListener("point", function (e) {
      var d;
      try { d = JSON.parse(e.data); } catch (x) { return; }
      if (!recu && bandeau) { bandeau.classList.add("recu"); recu = true; }
      point(d);
    });
    src.addEventListener("fin", function (e) {
      var r = "";
      try { r = JSON.parse(e.data).raison; } catch (x) { r = ""; }
      fermer(r === "session" ? T("session fermée : recharger la page") : T("15 min de direct : arrêté pour ne pas l'oublier"));
      bReprendre.textContent = "▶ " + T("Continuer en direct");
    });
    src.onerror = function () {
      // Flux refusé (trop de pages en direct, plus aucune machine) ou
      // serveur coupé : EventSource réessaie seul ; arrêt après un échec franc.
      if (src && src.readyState === 2) { fermer(T("direct indisponible pour le moment")); bReprendre.textContent = T("Réessayer"); }
    };
  }
  // fermer : titre (« En pause », « Arrêté ») et raison dans le bandeau.
  function fermer(raison, quoi) {
    if (src) { src.close(); src = null; }
    arret = raison || "";
    recu = false;
    bloc.classList.add("arrete");
    if (bandeau) { bandeau.classList.remove("recu"); bandeau.classList.add("arrete"); }
    if (arret && etat) {
      if (titre) { titre.textContent = quoi || T("Arrêté"); }
      etat.textContent = " · " + arret;
    }
    bPause.hidden = true;
    bReprendre.hidden = !arret;
  }
  function verifier() {
    if (arret) { return; }
    if (!document.hidden) {
      cacheLe = 0;
      ouvrir();
    } else if (src) {
      if (!cacheLe) { cacheLe = Date.now(); }
      if (Date.now() - cacheLe > 30000) { fermer(""); } // personne ne regarde : l'agent s'arrête
    }
  }
  bPause.addEventListener("click", function () { fermer(T("valeurs figées"), T("En pause")); bReprendre.textContent = T("Reprendre"); bReprendre.focus(); });
  bReprendre.addEventListener("click", function () { ouvrir(); });
  document.addEventListener("visibilitychange", verifier);
  setInterval(verifier, 2000);
  setInterval(texteEtat, 1000);
  verifier();
})();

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

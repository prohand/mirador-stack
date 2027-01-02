// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/12-logs.js : page Logs : détail, copier, zoom, mode direct.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Page Logs (SPEC § 33) : détail d'une ligne au clic, copier, zoom sur
// l'histogramme, mode direct. Le contenu des logs est toujours posé avec
// textContent (jamais comme du HTML).
(function () {
  function basculer(tr) {
    var d = tr.nextElementSibling;
    if (!d || !d.classList.contains("logs-detail")) { return; }
    d.hidden = !d.hidden;
    var b = tr.querySelector(".logs-bascule");
    if (b) { b.setAttribute("aria-expanded", d.hidden ? "false" : "true"); }
    tr.classList.toggle("ouvert", !d.hidden);
  }
  document.addEventListener("click", function (e) {
    var tr = e.target.closest && e.target.closest("[data-logs-ouvrir]");
    if (!tr) { return; }
    // L'heure est un vrai bouton (SPEC § 556) : le clavier et les lecteurs
    // d'écran passent par lui, la souris peut cliquer toute la ligne.
    if (e.target.closest(".logs-bascule")) { basculer(tr); return; }
    if (!e.target.closest("a, button") && !(window.getSelection && String(window.getSelection()))) { basculer(tr); }
  });
  function copier(texte, bouton) {
    if (navigator.clipboard && navigator.clipboard.writeText) { navigator.clipboard.writeText(texte).then(function () { copieFaite(bouton); }, function () {}); }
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
  function brancherZoom(svg) {
    if (!svg) { return; }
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
  brancherZoom(document.querySelector("[data-zoom-logs]"));

  // Histogramme de toute la période (SPEC § 334) : la page n'a lu que les
  // lignes les plus récentes, le serveur compte les autres une fois la page
  // affichée. En cas d'échec, le premier dessin reste, avec son explication.
  var carteHisto = document.querySelector("[data-histo-suite]");
  if (carteHisto && window.fetch) {
    carteHisto.setAttribute("aria-busy", "true");
    fetch(carteHisto.getAttribute("data-histo-suite"), { headers: { "X-Requested-With": "mirador" }, credentials: "same-origin", cache: "no-store" })
      .then(function (r) { if (!r.ok || r.redirected) { throw new Error(String(r.status)); } return r.text(); })
      .then(function (html) {
        carteHisto.innerHTML = html; // fragment du serveur (gabarit échappé)
        brancherZoom(carteHisto.querySelector("[data-zoom-logs]"));
        var tete = carteHisto.querySelector("[data-niveaux]");
        var n = tete ? tete.getAttribute("data-niveaux").split("|").filter(Boolean) : [];
        var cases = document.querySelectorAll("[data-nb-niveau] b");
        if (n.length === cases.length) { cases.forEach(function (c, i) { c.textContent = n[i]; }); }
      })
      .catch(function () { /* premier dessin gardé */ })
      .then(function () { carteHisto.removeAttribute("aria-busy"); });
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
  // Lignes gardées à l'écran pendant le direct : 1 000, ou ce que la page
  // montrait déjà. Sans limite, une heure de logs bavards rendait la page
  // de plus en plus lente (revue du 22/12, SPEC § 285).
  var MAX_LIGNES = Math.max(1000, document.querySelectorAll("tr.logs-ligne-log").length);
  function elaguer(corps) {
    var ls = corps.querySelectorAll("tr.logs-ligne-log");
    if (ls.length <= MAX_LIGNES) { return; }
    var x = ls[MAX_LIGNES - 1].nextElementSibling;
    if (x && x.classList.contains("logs-detail")) { x = x.nextElementSibling; }
    while (x) { var suite = x.nextElementSibling; x.remove(); x = suite; }
    // « Charger plus ancien » repart de la dernière ligne restée à l'écran.
    var t = parseInt(ls[MAX_LIGNES - 1].getAttribute("data-t"), 10), lien = document.querySelector(".logs-plus-ancien a");
    if (t && lien) { var u = new URL(lien.href); u.searchParams.set("avant", String(t + 1)); lien.href = u.href; }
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
      tr.setAttribute("data-t", String(l.t));
      cellule(tr, l.heure, "mono logs-heure");
      // Machine en gras, origine à côté ; pastille seulement pour
      // avertissement et erreur (même forme que les lignes de la page).
      var qui = cellule(tr, "", "logs-qui"), b = document.createElement("b"), o = document.createElement("small");
      if (l.fiche) {
        var fm = document.createElement("a");
        fm.className = "lien-nom";
        fm.href = l.fiche;
        fm.textContent = l.host;
        b.appendChild(fm);
      } else {
        b.textContent = l.host || "";
      }
      // Pastille de la source (SPEC § 247) : classe limitée à src-<lettres>.
      if (l.source) {
        var src = document.createElement("span");
        src.className = "logs-src " + (/^src-[a-z]+$/.test(l.classe_source || "") ? l.classe_source : "src-autre");
        src.textContent = l.source;
        src.title = l.source; // point de couleur sur la ligne (SPEC § 267)
        o.appendChild(src); o.appendChild(document.createTextNode(" "));
      }
      o.appendChild(document.createTextNode(l.origine || (l.source ? "" : l.job) || ""));
      if (l.flux) { var fl = document.createElement("span"); fl.className = "logs-flux"; fl.textContent = l.flux; o.appendChild(document.createTextNode(" ")); o.appendChild(fl); }
      qui.appendChild(b); qui.appendChild(o);
      var niv = cellule(tr, "", "logs-niveau");
      var libelle = l.classe === "err" ? T("Erreur") : l.classe === "warn" ? T("Avert.") : "";
      if (libelle) { var s = document.createElement("span"); s.className = "logs-niv " + l.classe; s.textContent = libelle; s.title = mettre(T("Niveau : %s"), l.niveau || ""); niv.appendChild(s); }
      var msg = cellule(tr, l.segs ? "" : l.msg, "logs-msg");
      // Morceaux colorés (SPEC § 234) : texte posé avec textContent, genre
      // limité à des lettres et chiffres (classe logs-<genre>).
      (l.segs || []).forEach(function (s) {
        if (!s[1] || !/^[a-z0-9]+$/.test(s[1])) { msg.appendChild(document.createTextNode(s[0])); return; }
        var sp = document.createElement("span");
        sp.className = "logs-" + s[1];
        ecrireAdresse(sp, s[0], s[2]);
        msg.appendChild(sp);
      });
      corps.insertBefore(tr, avant);
      avant = tr;
    });
    elaguer(corps);
    nouvelles += lignes.length;
  }
  function recevoir(lignes) {
    lignes.forEach(function (l) { dernier = Math.max(dernier, l.t); });
    // Chaque lot arrive de la ligne la plus récente à la plus ancienne : le
    // dernier lot passe devant. Borne mémoire : les 2 000 plus récentes.
    enAttente = lignes.concat(enAttente).slice(0, 2000);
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
      .then(function (r) { if (r.status === 401) { arreter(); return null; } return r.json(); })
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


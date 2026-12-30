// SPDX-License-Identifier: GPL-3.0-or-later
// attaques-direct.js : grand écran « Attaques en direct » (SPEC § 510).
//
//  - Lit /cybersecurity/live/stream (text/event-stream) : « avant » (dernières
//    lignes), « lignes » (nouvelles), « chiffres », « fond », « fin ».
//  - Trait orange jusqu'à vos serveurs : l'adresse a passé le pare-feu. Trait
//    bleu arrêté au cercle : le pare-feu l'a bloquée.
//  - Le flux est rouvert seul : coupure, serveur redémarré, fin des 30 minutes.
//  - « Masquer les adresses » : pour un écran vu par des visiteurs. Le choix
//    reste dans ce navigateur.
// Tout texte reçu est posé avec textContent.
"use strict";
(function () {
  var page = document.querySelector("[data-ad]");
  if (!page || !window.EventSource) { return; }
  var NS = "http://www.w3.org/2000/svg";
  function un(nom) { return page.querySelector("[data-ad-" + nom + "]"); }
  var carte = un("carte"), traits = un("traits"), fil = un("fil"), vide = un("vide"), etat = un("etat");
  var maison = carte.getAttribute("data-maison").split(",").map(Number);
  var centres = {};
  try { centres = JSON.parse(carte.getAttribute("data-centres")) || {}; } catch (e) { centres = {}; }
  var calme = window.matchMedia("(prefers-reduced-motion: reduce)");
  var MUR = 30, VIE = 9000, VIE_PASSE = 20000;
  var enPause = false, masque = false;
  try { masque = localStorage.getItem("mirador-attaques-masque") === "1"; } catch (e) { masque = false; }

  // --- Adresses masquées -----------------------------------------------------

  function montrer(ip) {
    if (!masque) { return ip; }
    if (ip.indexOf(":") >= 0) { return ip.split(":").slice(0, 2).join(":") + ":…"; }
    return ip.split(".").slice(0, 2).join(".") + ".x.x";
  }
  // Lien vers la fiche de l'adresse ; masquée : texte seul, sinon le lien la
  // dirait. Nouvel onglet : le grand écran reste ouvert.
  function ecrireAdresse(code) {
    code.textContent = "";
    if (masque || !/^\/address\?/.test(code.fiche || "")) { code.textContent = montrer(code.adresse); return; }
    var a = document.createElement("a");
    a.className = "fiche-ip";
    a.href = code.fiche;
    a.target = "_blank";
    a.rel = "noopener";
    a.textContent = code.adresse;
    code.appendChild(a);
  }
  var boutonMasquer = un("masquer");
  function ecrireAdresses() {
    boutonMasquer.setAttribute("aria-pressed", String(masque));
    var l = fil.querySelectorAll("code");
    for (var i = 0; i < l.length; i++) { ecrireAdresse(l[i]); }
  }
  boutonMasquer.addEventListener("click", function () {
    masque = !masque;
    try { localStorage.setItem("mirador-attaques-masque", masque ? "1" : "0"); } catch (e) { /* navigation privée */ }
    ecrireAdresses();
  });

  // --- Fil -------------------------------------------------------------------

  function morceau(parent, balise, texte) {
    var e = document.createElement(balise);
    e.textContent = texte;
    parent.appendChild(e);
    return e;
  }
  function ajouterLigne(ev, neuve) {
    var li = document.createElement("li");
    li.className = (ev.x ? "passe" : "") + (neuve ? " neuve" : "");
    morceau(li, "time", ev.h);
    morceau(li, "span", ev.d || "");
    var ip = morceau(li, "code", "");
    ip.adresse = ev.ip;
    ip.fiche = ev.f;
    ecrireAdresse(ip);
    morceau(li, "em", ev.l);
    morceau(li, "small", ev.q + (ev.n > 1 ? " ×" + ev.n : ""));
    fil.insertBefore(li, fil.firstChild);
    vide.hidden = true;
  }
  // Autant de lignes que la hauteur en montre (12 sur un petit écran). Les
  // blocages, bien plus nombreux, partent les premiers : une attaque passée
  // reste visible, sans prendre plus de la moitié de la liste.
  function couper() {
    var large = window.innerWidth >= 1200;
    while (fil.children.length > 1 && (large ? fil.scrollHeight > fil.clientHeight + 1 : fil.children.length > 12)) {
      var passes = fil.querySelectorAll(".passe"), n = fil.children.length;
      var retirer = fil.lastElementChild;
      if (passes.length * 2 <= n) {
        while (retirer && retirer.classList.contains("passe")) { retirer = retirer.previousElementSibling; }
      } else {
        retirer = passes[passes.length - 1];
      }
      (retirer || fil.lastElementChild).remove();
    }
  }

  // --- Carte -----------------------------------------------------------------

  function dessiner(nom, attributs, parent) {
    var e = document.createElementNS(NS, nom);
    for (var k in attributs) { e.setAttribute(k, attributs[k]); }
    parent.appendChild(e);
    return e;
  }
  function f(v) { return v.toFixed(1); }
  // chemin : arc du pays vers vos serveurs, coupé au cercle pour un blocage.
  // Pays dans le cercle : pas de trait bleu, seulement son point.
  function chemin(p, passe) {
    var x = p[0], y = p[1], cx = (x + maison[0]) / 2, cy = Math.min(y, maison[1]) - Math.abs(x - maison[0]) * 0.25 - 12;
    if (passe) {
      if (Math.hypot(x - maison[0], y - maison[1]) < 1) { return null; }
      return { d: "M" + f(x) + " " + f(y) + " Q" + f(cx) + " " + f(cy) + " " + f(maison[0]) + " " + f(maison[1]) };
    }
    if (Math.hypot(x - maison[0], y - maison[1]) <= MUR) { return null; }
    // Premier passage dans le cercle, puis la moitié de courbe qui le précède.
    for (var u = 0.02; u < 1; u += 0.01) {
      var a = 1 - u, bx = a * a * x + 2 * a * u * cx + u * u * maison[0], by = a * a * y + 2 * a * u * cy + u * u * maison[1];
      if (Math.hypot(bx - maison[0], by - maison[1]) <= MUR) {
        return { d: "M" + f(x) + " " + f(y) + " Q" + f(x + (cx - x) * u) + " " + f(y + (cy - y) * u) + " " + f(bx) + " " + f(by), fin: [bx, by] };
      }
    }
    return null;
  }
  var actifs = {}; // pays et sorte → dessin en cours (un seul à la fois)
  function tracer(ev) {
    var p = centres[ev.p];
    if (!p) { return; }
    var cle = ev.p + (ev.x ? "+" : "-"), a = actifs[cle];
    if (!a) {
      var g = dessiner("g", { "class": ev.x ? "ad-passe" : "ad-arret" }, traits), c = chemin(p, ev.x);
      if (c) { dessiner("path", { d: c.d }, g); }
      if (c && c.fin) { dessiner("circle", { cx: f(c.fin[0]), cy: f(c.fin[1]), r: 2.4, "class": "ad-choc" }, g); }
      dessiner("circle", { cx: p[0], cy: p[1], r: ev.x ? 3.6 : 2.8 }, g);
      if (ev.x) { dessiner("circle", { cx: p[0], cy: p[1], r: 10, "class": "ad-halo" }, g); }
      a = actifs[cle] = { g: g, d: c && c.d };
    }
    clearTimeout(a.minuterie);
    a.g.classList.remove("eteint");
    a.minuterie = setTimeout(function () {
      a.g.classList.add("eteint");
      a.minuterie = setTimeout(function () { a.g.remove(); delete actifs[cle]; }, 1500);
    }, ev.x ? VIE_PASSE : VIE);
    if (a.d && !calme.matches && !document.hidden) {
      var point = dessiner("circle", { r: ev.x ? 3 : 2, "class": "ad-voyage" }, a.g);
      var m = dessiner("animateMotion", { dur: "1.1s", begin: "indefinite", fill: "freeze", path: a.d }, point);
      try { m.beginElement(); } catch (e) { /* ancien navigateur : point immobile */ }
      setTimeout(function () { point.remove(); }, 1200);
    }
  }
  // fond : depuis hier, un rond par pays selon le nombre d'adresses passées
  // (SPEC § 516). Le trait d'un pays part de son rond.
  function ronds(l, parent, bouge) {
    parent.textContent = "";
    l.forEach(function (r) {
      dessiner("circle", { cx: r.x, cy: r.y, r: r.r }, parent);
      if (r.t) { dessiner("text", { x: r.x, y: r.y, "font-size": r.f }, parent).textContent = r.t; }
      if (bouge) { centres[r.c] = [r.x, r.y]; }
    });
  }
  function fond(m) {
    var l = carte.querySelectorAll("[data-code]");
    for (var i = 0; i < l.length; i++) { l[i].setAttribute("class", "ad-pays " + (m.p[l[i].getAttribute("data-code")] || "")); }
    ronds(m.m, un("monde"), true);
    ronds(m.e, un("europe"), false);
    un("zoom").hidden = m.e.length === 0;
  }

  // --- Chiffres --------------------------------------------------------------

  function chiffres(m) {
    un("heure").textContent = m.h;
    un("periode").textContent = m.p;
    for (var k in m.c) {
      var c = page.querySelector('[data-ad-case="' + k + '"]');
      if (!c) { continue; }
      c.querySelector("[data-ad-total]").textContent = m.c[k].t;
      c.classList.toggle("zero", m.c[k].t === "0");
      var r = c.querySelectorAll("rect");
      for (var i = 0; i < r.length; i++) {
        r[i].setAttribute("height", m.c[k].b[i]);
        r[i].setAttribute("y", 100 - m.c[k].b[i]);
      }
    }
  }

  // --- Flux ------------------------------------------------------------------

  var source = null, fini = false, essais = 0, prochain = 0, suite = false;
  function dire(cle) {
    var t = page.getAttribute("data-txt-" + cle);
    etat.classList.toggle("coupe", cle !== "direct");
    if (etat.textContent !== t) { etat.textContent = t; }
  }
  function lire(e) { try { return JSON.parse(e.data); } catch (x) { return null; } }
  function fermer() { if (source) { source.close(); source = null; } }
  function ouvrir() {
    if (source || fini || document.hidden || Date.now() < prochain) { return; }
    source = new EventSource(page.getAttribute("data-ad"));
    source.addEventListener("avant", function (e) {
      essais = 0; prochain = 0; dire("direct");
      var l = lire(e) || [];
      // Flux rouvert à la fin des 30 minutes : la liste continue.
      if (enPause || suite) { suite = false; return; }
      fil.textContent = "";
      vide.hidden = l.length > 0;
      l.forEach(function (ev) { ajouterLigne(ev, false); });
      couper();
    });
    source.addEventListener("lignes", function (e) {
      if (enPause) { return; }
      var l = lire(e) || [], vus = {};
      l.forEach(function (ev) { ajouterLigne(ev, true); });
      couper();
      // Une rafale : un seul dessin par pays et par sorte.
      l.forEach(function (ev) {
        var cle = ev.p + ev.x;
        if (!vus[cle]) { vus[cle] = true; tracer(ev); }
      });
    });
    source.addEventListener("chiffres", function (e) { var m = lire(e); if (m) { chiffres(m); } });
    source.addEventListener("fond", function (e) { var m = lire(e); if (m) { fond(m); } });
    source.addEventListener("fin", function (e) {
      var m = lire(e) || {};
      fermer();
      if (m.raison === "session") { fini = true; dire("session"); } else { suite = true; }
    });
    // Coupure : nouvel essai après 3, 6, 12… 60 secondes.
    source.addEventListener("error", function () {
      fermer();
      dire("coupe");
      prochain = Date.now() + Math.min(60, 3 * Math.pow(2, essais)) * 1000;
      suite = false;
      if (essais < 6) { essais++; }
      if (essais > 1) { sessionFermee(); }
    });
  }
  // Serveur redémarré ou session finie : la page renvoie vers la connexion.
  function sessionFermee() {
    fetch(location.href, { method: "HEAD", redirect: "manual", credentials: "same-origin" }).then(function (r) {
      if (r.type === "opaqueredirect" || r.status === 401 || r.status === 403) { fini = true; dire("session"); }
    }).catch(function () { /* serveur injoignable : nouvel essai plus tard */ });
  }
  // Page cachée plus de 30 s : la place est rendue, reprise au retour.
  var cachee = 0;
  function verifier() {
    if (!document.hidden) { cachee = 0; ouvrir(); return; }
    if (!cachee) { cachee = Date.now(); }
    if (Date.now() - cachee > 30000) { fermer(); }
  }
  document.addEventListener("visibilitychange", verifier);
  window.addEventListener("pageshow", verifier);
  window.addEventListener("pagehide", fermer);
  setInterval(verifier, 1000);

  // --- Boutons ---------------------------------------------------------------

  // Pause : le fil et la carte s'arrêtent, les chiffres continuent.
  un("pause").addEventListener("click", function () {
    enPause = !enPause;
    this.setAttribute("aria-pressed", String(enPause));
    if (!enPause) { fermer(); prochain = 0; ouvrir(); } // les lignes manquées
  });
  var plein = un("plein"), racine = document.documentElement;
  function boutonPlein() { plein.hidden = !document.fullscreenEnabled || !!document.fullscreenElement; }
  plein.addEventListener("click", function () { racine.requestFullscreen().catch(function () { /* refusé */ }); });
  document.addEventListener("fullscreenchange", function () { boutonPlein(); couper(); });
  // Échap : sort du plein écran (navigateur), puis de la page.
  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && !document.fullscreenElement) { location.href = un("quitter").href; }
  });
  window.addEventListener("resize", couper);
  // Curseur caché après 3 s sans bouger la souris.
  var souris = 0;
  function bouge() {
    racine.classList.remove("mur-sans-curseur");
    clearTimeout(souris);
    souris = setTimeout(function () { racine.classList.add("mur-sans-curseur"); }, 3000);
  }
  document.addEventListener("mousemove", bouge);

  boutonPlein();
  bouge();
  ecrireAdresses();
  verifier();
})();

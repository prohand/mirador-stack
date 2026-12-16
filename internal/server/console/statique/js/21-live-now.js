// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/21-live-now.js : « En ce moment » en direct sur la page d'une machine.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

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
    c.boite.classList.remove("vide"); // place gardée jusque-là (SPEC § 227.4)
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


// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/27-bande-passante-direct.js : bande passante « En direct ».
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/LISEZMOI.md). Mode strict donné par 01-base.js.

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


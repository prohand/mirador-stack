// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/32-web-traffic-requests.js : trafic web, page « Requêtes » en direct.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Trafic web › Requêtes (SPEC § 219.16) : un seul flux pour la page
// (EventSource). Chaque seconde : les requêtes qui passent le filtre (le
// filtre est dans l'adresse ; le serveur et les agents l'appliquent).
//   - 1 000 lignes gardées, la plus récente en haut ;
//   - Pause : l'écran se fige, les requêtes continuent d'arriver et
//     s'affichent à la reprise (1 000 au plus) ;
//   - Vider l'écran ; Exporter (CSV) : les lignes gardées ;
//   - cliquer une valeur l'ajoute aux filtres ; changer un filtre ne
//     recharge pas la page (SPEC § 219.17) : la barre est remplacée, les
//     lignes à l'écran qui passent le nouveau filtre restent, le flux est
//     rouvert avec le nouveau filtre ;
//   - sur téléphone, la barre des filtres est repliée (« Filtres (n) ») ;
//   - arrêt 30 s après que la page est cachée, coupure du serveur à 15 min.
// Tout ce qui vient des journaux est posé avec textContent : rien n'est lu
// comme du HTML.
(function () {
  // Avant tout le reste : la vue « Erreurs 5xx (24 h) », sans flux en direct,
  // a la même barre (SPEC § 621).
  var etroit = window.matchMedia ? window.matchMedia("(max-width: 700px)") : null;
  function plier() {
    var pl = document.querySelector("[data-rq-plier]");
    if (pl && etroit) { pl.open = !etroit.matches; }
  }
  plier();
  if (etroit && etroit.addEventListener) { etroit.addEventListener("change", plier); }

  var bloc = document.querySelector("[data-rq]");
  if (!bloc) { return; }
  var url = bloc.getAttribute("data-rq");
  if (!url || !window.EventSource) { return; }
  var bandeau = bloc.querySelector(".bpd-bandeau"), etat = bloc.querySelector("[data-rq-etat]"), titre = bloc.querySelector("[data-rq-titre]");
  var bPause = bloc.querySelector("[data-rq-pause]"), bReprendre = bloc.querySelector("[data-rq-reprendre]");
  var bVider = bloc.querySelector("[data-rq-vider]"), bCSV = bloc.querySelector("[data-rq-csv]");
  var tab = bloc.querySelector("[data-rq-tab]"), corps = bloc.querySelector("[data-rq-lignes]");
  var taux = bloc.querySelector("[data-rq-taux]"), avisEch = bloc.querySelector("[data-rq-ech]"), listeSites = bloc.querySelector("[data-rq-sites]");
  var avecClient = !!(tab && tab.hasAttribute("data-rq-client")), filtre = bloc.getAttribute("data-rq-filtre") === "1";
  var maxS = parseInt(bloc.getAttribute("data-max"), 10) || 900;
  var MAXL = 1000;
  var gardees = [];  // lignes à l'écran (la plus ancienne d'abord)
  var attente = [];  // arrivées pendant la pause
  var secondes = []; // [vues, n, approx] des 10 dernières secondes
  var sitesVus = {}, nbSites = 0;
  var src = null, ouvertLe = 0, arret = "", cacheLe = 0, nbMachines = 0, enPause = false;
  var refaire = false, demande = 0; // filtre changé : fusionner le début du nouveau flux

  var EN = document.documentElement.lang === "en";
  function nombre(v, d) { return v.toLocaleString(EN ? "en-US" : "fr-FR", { maximumFractionDigits: d, minimumFractionDigits: d }); }
  function taille(n) {
    if (n < 0) { return "—"; }
    if (n >= 1048576) { return nombre(n / 1048576, 1) + (EN ? " MB" : " Mo"); }
    if (n >= 1024) { return Math.round(n / 1024) + (EN ? " kB" : " Ko"); }
    return Math.round(n) + (EN ? " B" : " o");
  }
  function ms(s) {
    if (s < 0) { return "—"; }
    if (s >= 1) { return nombre(s, 2) + " s"; }
    return Math.round(s * 1000) + " ms";
  }
  // Heure dans le fuseau de mirador (<body data-fuseau>), comme partout
  // ailleurs, pas dans celui du navigateur (revue du 22/12, SPEC § 285).
  var formatHeure = (function (f) {
    var o = { year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23" };
    try { return new Intl.DateTimeFormat("fr-FR", Object.assign({ timeZone: f || undefined }, o)); } catch (e) { return new Intl.DateTimeFormat("fr-FR", o); }
  })(document.body.getAttribute("data-fuseau"));
  // chiffres : ["2026", "12", "22", "09", "30", "15"].
  function chiffres(d) {
    var c = formatHeure.format(d).match(/\d+/g); // « 22/12/2026 09:30:15 »
    return [c[2], c[1], c[0], c[3], c[4], c[5]];
  }
  function trois(n) { return (n < 10 ? "00" : n < 100 ? "0" : "") + n; }
  function nomSite(s) {
    if (s === "-") { return T("sans nom"); }
    if (s === "autres") { return T("autres"); }
    return s;
  }

  // --- Filtre côté navigateur : le même que celui du serveur
  // (protocole.FiltreDirect.Accepte, plus la machine et le pays), pour
  // garder à l'écran les lignes qui passent le nouveau filtre. ---
  function lireFiltre(search) {
    var p = new URLSearchParams(search), f = {};
    ["machine", "site", "codes", "methode", "chemin", "client", "logiciel", "pays"].forEach(function (k) { f[k] = (p.get(k) || "").trim(); });
    f.methode = f.methode.toUpperCase();
    f.codes = f.codes.toLowerCase();
    f.pays = f.pays.toUpperCase();
    f.lent = parseInt(p.get("lent"), 10) || 0;
    f.qui = ["application", "proxy", "muette"].indexOf(p.get("qui")) + 1;
    // Ce qu'on écarte (SPEC § 602) : listes séparées par des virgules.
    f.sauf = {};
    ["site", "codes", "methode", "chemin", "client", "logiciel", "pays"].forEach(function (k) {
      f.sauf[k] = (p.get("sauf_" + k) || "").split(",").filter(function (v) { return v; });
    });
    return f;
  }
  var NAV = { Firefox: 1, Chrome: 1, Safari: 1, Edge: 1, Opera: 1 };
  function navigateur(l) { return NAV[(l || "").split(" ")[0]] === 1; }
  function codeOk(f, c) {
    if (f === "err") { return c >= 400 && c <= 599; }
    if (/^[1-5]xx$/.test(f)) { return Math.floor(c / 100) === parseInt(f.charAt(0), 10); }
    return String(c) === f;
  }
  function logicielOk(f, l) {
    var robot = l.indexOf("robot") === 0;
    if (f === "navigateurs") { return navigateur(l); }
    if (f === "robots") { return robot; }
    if (f === "outils") { return !robot && !navigateur(l) && l !== "" && l !== "-" && l !== "autre"; }
    return l === f;
  }
  // codeDrapeau : « 🇫🇷 » → « FR » ("" si ce n'est pas un drapeau).
  function codeDrapeau(p) {
    var cs = Array.from(p || "");
    if (cs.length !== 2) { return ""; }
    var out = "";
    for (var i = 0; i < 2; i++) {
      var n = cs[i].codePointAt(0) - 0x1F1E6;
      if (n < 0 || n > 25) { return ""; }
      out += String.fromCharCode(65 + n);
    }
    return out;
  }
  function clientOk(f, cl) {
    var etoile = f.slice(-1) === "*";
    if (etoile) { f = f.slice(0, -1); }
    return etoile || /[.:]$/.test(f) ? cl.indexOf(f) === 0 : cl === f;
  }
  function cheminOk(f, ch) { return ch.toLowerCase().indexOf(f.toLowerCase()) >= 0; }
  function accepte(f, x) {
    if (f.machine && x.m !== f.machine) { return false; }
    if (f.site && x.s !== f.site) { return false; }
    if (f.methode && x.me !== f.methode) { return false; }
    if (f.codes && !codeOk(f.codes, x.c || 0)) { return false; }
    if (f.chemin && !cheminOk(f.chemin, x.ch || "")) { return false; }
    if (f.client && !clientOk(f.client, x.cl || "")) { return false; }
    if (f.logiciel && !logicielOk(f.logiciel, x.l || "")) { return false; }
    if (f.lent && (x.d < 0 || x.d * 1000 < f.lent)) { return false; }
    if (f.pays && codeDrapeau(x.p) !== f.pays) { return false; }
    if (f.qui && x.q !== f.qui) { return false; }
    return !(f.sauf.site.indexOf(x.s) >= 0 || f.sauf.methode.indexOf(x.me || "") >= 0 ||
      f.sauf.codes.some(function (v) { return codeOk(v, x.c || 0); }) ||
      f.sauf.chemin.some(function (v) { return cheminOk(v, x.ch || ""); }) ||
      f.sauf.client.some(function (v) { return clientOk(v, x.cl || ""); }) ||
      f.sauf.logiciel.some(function (v) { return logicielOk(v, x.l || ""); }) ||
      f.sauf.pays.indexOf(codeDrapeau(x.p)) >= 0);
  }

  // Lien « ajouter ce filtre » : la page avec ce paramètre en plus.
  function lienFiltre(cle, val) { return filtreRequete(cle, val); }
  function cellule(tr, texte, classe) {
    var td = document.createElement("td");
    if (classe) { td.className = classe; }
    if (texte !== null) { td.textContent = texte; }
    tr.appendChild(td);
    return td;
  }
  // Cellule dont la valeur est un lien vers le filtre (valeur vide : « — »).
  function celluleFiltre(tr, texte, cle, val, classe) {
    var td = cellule(tr, null, classe);
    if (!val) { td.textContent = "—"; td.classList.add("doux"); return td; }
    var a = document.createElement("a");
    a.className = "rq-f";
    a.href = lienFiltre(cle, val);
    a.textContent = texte;
    a.title = T("Filtrer sur cette valeur");
    td.appendChild(a);
    return td;
  }

  function ligne(x) {
    var tr = document.createElement("tr"), d = new Date(x.t);
    if (x.c >= 500) { tr.className = "rq-err"; }
    var h = cellule(tr, chiffres(d).slice(3).join(":"), "rq-h");
    var sm = document.createElement("span");
    sm.className = "doux";
    sm.textContent = "." + trois(d.getMilliseconds());
    h.appendChild(sm);
    var qui = celluleFiltre(tr, x.m, "machine", x.m, "rq-col-m");
    if (x.m) { qui.appendChild(iconeMachine(x.m)); }
    celluleFiltre(tr, nomSite(x.s), "site", x.s);
    celluleFiltre(tr, x.me || "", "methode", x.me, "tw-tel-cache rq-me");
    var ch = celluleFiltre(tr, x.ch || "", "chemin", x.ch, "rq-ch");
    if (x.ch) { ch.title = x.ch; }
    var code = cellule(tr, null, "n");
    if (x.c) {
      var a = document.createElement("a");
      a.className = "rq-c rq-" + Math.floor(x.c / 100);
      a.href = lienFiltre("codes", String(x.c));
      a.textContent = String(x.c);
      a.title = T("Filtrer sur cette valeur");
      code.appendChild(a);
    } else {
      code.textContent = "tcp";
      code.classList.add("doux");
    }
    // Qui a répondu (SPEC § 599) : colonne montrée dès qu'un journal le dit.
    if (x.q && tab) { tab.classList.add("rq-avec-origine"); }
    celluleFiltre(tr, [null, T("application"), T("proxy seul"), T("pas de réponse")][x.q || 0], "qui", ["", "application", "proxy", "muette"][x.q || 0],
      "rq-col-q tw-tel-cache" + (x.q === 3 ? " rq-muette" : ""));
    var du = cellule(tr, ms(x.d), "n" + (x.d >= 1 ? " rq-lent" : ""));
    if (x.a) { du.title = mettre(T("dont application : %s"), ms(x.a)); }
    cellule(tr, taille(x.o), "n doux tw-tel-cache");
    if (avecClient) {
      var cl = celluleFiltre(tr, x.cl || "", "client", x.cl, "tw-tel-cache rq-cl");
      var pays = codeDrapeau(x.p);
      if (pays && x.cl) {
        // Drapeau : filtre sur le pays (GeoIP du serveur).
        var ap = document.createElement("a");
        ap.className = "rq-pays";
        ap.href = lienFiltre("pays", pays);
        ap.textContent = x.p;
        ap.title = mettre(T("Filtrer sur ce pays (%s)"), pays);
        cl.insertBefore(ap, cl.firstChild);
      } else if (x.p && x.cl) {
        cl.insertBefore(document.createTextNode(x.p + " "), cl.firstChild);
      }
      if (x.f) { cl.appendChild(iconeFiche(x.cl)); }
    }
    celluleFiltre(tr, x.l || "", "logiciel", x.l && x.l !== "-" ? x.l : "", "tw-tel-cache");
    return tr;
  }

  // Nouvelles lignes (de la plus ancienne à la plus récente) : en haut.
  function montrer(ls) {
    if (!corps || !ls.length) { return; }
    var vide = corps.querySelector(".rq-attente");
    if (vide) { vide.remove(); }
    if (ls.length > MAXL) { ls = ls.slice(ls.length - MAXL); }
    var frag = document.createDocumentFragment();
    for (var i = ls.length - 1; i >= 0; i--) { frag.appendChild(ligne(ls[i])); }
    corps.insertBefore(frag, corps.firstChild);
    while (corps.children.length > MAXL) { corps.removeChild(corps.lastChild); }
  }
  function optionSite(s) {
    if (!listeSites) { return; }
    var o = document.createElement("option");
    o.value = s;
    listeSites.appendChild(o);
  }
  function garder(ls) {
    ls.forEach(function (x) {
      gardees.push(x);
      if (x.s && x.s !== "-" && x.s !== "autres" && !sitesVus[x.s] && nbSites < 200) {
        sitesVus[x.s] = true; nbSites++;
        optionSite(x.s);
      }
    });
    if (gardees.length > MAXL) { gardees = gardees.slice(gardees.length - MAXL); }
  }
  function recevoir(ls) {
    if (!ls || !ls.length) { return; }
    if (enPause) {
      attente = attente.concat(ls);
      if (attente.length > MAXL) { attente = attente.slice(attente.length - MAXL); }
      texteEtat();
      return;
    }
    garder(ls);
    montrer(ls);
    resumer();
  }
  // Résumé des lignes affichées (SPEC § 601) : toutes les 5 s au plus.
  var resume = resumeRequetes(bloc, function (x) {
    var i = gardees.indexOf(x);
    return i >= 0 && !!corps && viserLigne(corps.children[gardees.length - 1 - i]);
  }), resumeLe = 0, resumePrevu = 0;
  function resumer(force) {
    if (!resume) { return; }
    var reste = Math.min(5000, resumeLe + 5000 - Date.now());
    if (!force && reste > 0) {
      // Trop tôt : plus tard, même si plus rien n'arrive d'ici là.
      if (!resumePrevu) { resumePrevu = setTimeout(function () { resumePrevu = 0; resumer(); }, reste); }
      return;
    }
    clearTimeout(resumePrevu);
    resumePrevu = 0;
    resumeLe = Date.now();
    resume(gardees.slice(), force);
  }
  function videEcran(texte) {
    if (!corps) { return; }
    corps.textContent = "";
    var tr = document.createElement("tr");
    tr.className = "rq-attente";
    var td = cellule(tr, texte, "doux");
    td.colSpan = 11;
    corps.appendChild(tr);
  }

  function cle(x) { return x.t + "|" + x.m + "|" + x.s + "|" + x.ch + "|" + x.cl + "|" + x.c; }
  // redessiner : tout le tableau d'après les lignes gardées.
  function redessiner() {
    if (!corps) { return; }
    corps.textContent = "";
    if (!gardees.length) { videEcran(T("aucune ligne à l'écran pour ce filtre : les nouvelles requêtes s'affichent ici")); return; }
    montrer(gardees.slice());
  }

  // --- Changer de filtre sans recharger la page (SPEC § 219.17). ---
  function appliquer(href) {
    if (!window.fetch || !window.DOMParser || !window.history || !history.replaceState) { window.location.href = href; return; }
    var n = ++demande;
    fetch(href, { credentials: "same-origin", headers: { Accept: "text/html" } }).then(function (r) {
      if (!r.ok || r.redirected) { throw new Error("page"); }
      return r.text();
    }).then(function (html) {
      if (n !== demande) { return; } // un autre filtre a été demandé depuis
      var doc = new DOMParser().parseFromString(html, "text/html");
      var nb = doc.querySelector("[data-rq]"), nf = doc.querySelector("[data-rq-filtres]"), af = bloc.querySelector("[data-rq-filtres]");
      var nu = nb ? nb.getAttribute("data-rq") : "";
      if (!nf || !af || !nu) { window.location.href = href; return; } // plus de direct : page entière
      var pl = af.querySelector("[data-rq-plier]"), ouvert = pl ? pl.open : true;
      var nouv = document.importNode(nf, true);
      af.parentNode.replaceChild(nouv, af);
      pl = nouv.querySelector("[data-rq-plier]");
      if (pl) { pl.open = ouvert; }
      var no = doc.querySelector(".onglets"), ao = document.querySelector(".onglets");
      if (no && ao) { ao.parentNode.replaceChild(document.importNode(no, true), ao); }
      // Adresse propre (celle que le serveur a relue) : onglet actif.
      var actif = no && no.querySelector("a.actif");
      var propre = actif ? actif.getAttribute("href") : href;
      history.replaceState(null, "", propre);
      url = nu;
      bloc.setAttribute("data-rq", nu);
      filtre = nb.getAttribute("data-rq-filtre") === "1";
      bloc.setAttribute("data-rq-filtre", filtre ? "1" : "");
      // Sites déjà vus : de nouveau proposés dans la nouvelle barre.
      listeSites = bloc.querySelector("[data-rq-sites]");
      Object.keys(sitesVus).forEach(optionSite);
      // Lignes à l'écran : seules celles qui passent le nouveau filtre.
      var f = lireFiltre(propre.indexOf("?") >= 0 ? propre.slice(propre.indexOf("?") + 1) : "");
      gardees = gardees.filter(function (x) { return accepte(f, x); });
      attente = attente.filter(function (x) { return accepte(f, x); });
      secondes = [];
      if (taux) { taux.textContent = T("en attente du premier relevé"); }
      if (avisEch) { avisEch.hidden = true; }
      redessiner();
      resumer(true);
      if (src) { src.close(); src = null; }
      arret = "";
      refaire = true;
      ouvrir();
      bPause.hidden = enPause; bReprendre.hidden = !enPause;
    }).catch(function () { if (n === demande) { window.location.href = href; } });
  }
  document.addEventListener("click", function (e) {
    if (e.defaultPrevented || e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) { return; }
    var a = e.target.closest && e.target.closest("a.rq-f, a.rq-c, a.rq-pays, a[data-rq-lien], .rq-barre .segment a");
    if (!a || !bloc.contains(a)) { return; }
    e.preventDefault();
    appliquer(a.getAttribute("href"));
  });
  document.addEventListener("submit", function (e) {
    var fo = e.target;
    if (e.defaultPrevented || !fo.matches || !fo.matches("[data-rq-barre]")) { return; }
    e.preventDefault();
    var p = new URLSearchParams();
    new FormData(fo).forEach(function (v, k) {
      v = String(v).trim();
      if (v) { p.append(k, v); }
    });
    var q = p.toString();
    appliquer(fo.getAttribute("action") + (q ? "?" + q : ""));
  });
  // Téléphone : barre des filtres repliée ; ordinateur : toujours ouverte.
  // Requêtes par seconde qui passent le filtre (10 dernières secondes).
  function compter(p) {
    secondes.push([p.vues || 0, p.n || 0, !!p.approx]);
    if (secondes.length > 10) { secondes.shift(); }
    var v = 0, n = 0, approx = false;
    secondes.forEach(function (s) { v += s[0]; n += s[1]; approx = approx || s[2]; });
    var s = secondes.length || 1, ns = nombre(n / s, n / s >= 10 ? 0 : 1), vs = nombre(v / s, v / s >= 10 ? 0 : 1);
    if (!taux) { return; }
    taux.textContent = "";
    var b = document.createElement("strong");
    b.textContent = (approx ? "≈ " : "") + ns + " " + T("req/s");
    taux.appendChild(b);
    taux.appendChild(document.createTextNode(filtre ? " " + mettre(T("correspondent sur %s"), vs) : " " + T("au total")));
    if (avisEch) { avisEch.hidden = !p.ech; }
  }

  // --- Export CSV : les lignes gardées (pause comprise). ---
  function champCSV(v) {
    // Pas de formule dans un tableur (=, +, -, @ en tête, ou après un signe où
    // il couperait la colonne) : même règle que texte.Cellule du serveur.
    v = (v === undefined || v === null ? "" : String(v)).replace(/(^|[;,\t\r\n][\s"]*)([=+\-@\t\r])/g, "$1'$2");
    return /[",;\n\r]/.test(v) ? '"' + v.replace(/"/g, '""') + '"' : v;
  }
  function exporter() {
    var l = gardees.concat(attente);
    // « ; » et titres lisibles, comme les exports du serveur (SPEC § 573).
    var lignes = [[T("Heure"), T("Machine"), T("Site"), T("Méthode"), T("Chemin"), T("Code"), T("Durée (ms)"), T("Octets"), T("Client"), T("Pays"),
      T("Logiciel"), T("Réponse de"), T("Durée de l'application (ms)")].map(champCSV).join(";")];
    l.forEach(function (x) {
      lignes.push([new Date(x.t).toISOString(), x.m, x.s, x.me, x.ch, x.c || "tcp", x.d >= 0 ? Math.round(x.d * 1000) : "",
        x.o >= 0 ? x.o : "", x.cl, x.p, x.l, ["", T("application"), "proxy", T("aucune")][x.q || 0], x.a ? Math.round(x.a * 1000) : ""].map(champCSV).join(";"));
    });
    var c = chiffres(new Date()), nom = "requetes-" + c.slice(0, 3).join("") + "-" + c.slice(3).join("") + ".csv";
    var blob = new Blob(["﻿" + lignes.join("\r\n") + "\r\n"], { type: "text/csv;charset=utf-8" });
    var a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = nom;
    document.body.appendChild(a);
    a.click();
    setTimeout(function () { URL.revokeObjectURL(a.href); a.remove(); }, 1000);
  }

  // --- Flux. ---
  function texteEtat() {
    if (arret || !etat || !src) { return; }
    if (titre) { titre.textContent = enPause ? T("En pause") : T("En direct"); }
    var t = " · " + mettre(nbMachines > 1 ? T("%d machines suivies") : T("%d machine suivie"), nbMachines);
    if (enPause) { t += " · " + mettre(T("%d requêtes en attente"), attente.length); }
    etat.textContent = t + " · " + mettre(T("s'arrête dans %s"), dureePrecise(maxS - (Date.now() - ouvertLe) / 1000));
  }
  function ouvrir() {
    if (src) { return; }
    arret = "";
    if (bandeau) { bandeau.classList.toggle("arrete", enPause); }
    ouvertLe = Date.now();
    src = new EventSource(url);
    texteEtat();
    src.addEventListener("debut", function (e) {
      var d;
      try { d = JSON.parse(e.data); } catch (x) { return; }
      if (d.max) { maxS = d.max; }
      nbMachines = (d.machines || []).length;
      if (tab) { tab.classList.toggle("rq-une-machine", nbMachines < 2); }
      // Reprise après une coupure : les lignes déjà à l'écran restent ;
      // seules les plus récentes que la dernière sont ajoutées. Après un
      // changement de filtre : les 10 dernières secondes sont fusionnées
      // (sans doublon) avec ce qui reste à l'écran.
      // Pendant une pause, les lignes reçues attendent : elles comptent aussi.
      var tout = gardees.concat(attente);
      var der = tout.length ? tout[tout.length - 1].t : 0, ls;
      if (refaire) {
        refaire = false;
        var vu = {};
        tout.forEach(function (x) { vu[cle(x)] = 1; });
        ls = (d.lignes || []).filter(function (x) { return !vu[cle(x)]; });
        if (ls.length && !enPause) {
          garder(ls);
          gardees.sort(function (a, b) { return a.t - b.t; });
          redessiner();
          resumer(true);
          ls = [];
        }
      } else {
        ls = (d.lignes || []).filter(function (x) { return x.t > der; });
      }
      if (!gardees.length && !ls.length) { videEcran(T("en attente des premières requêtes…")); }
      recevoir(ls);
      attente.sort(function (a, b) { return a.t - b.t; });
      texteEtat();
      bPause.hidden = enPause; bReprendre.hidden = !enPause;
    });
    src.addEventListener("point", function (e) {
      var d;
      try { d = JSON.parse(e.data); } catch (x) { return; }
      if (bandeau) { bandeau.classList.add("recu"); }
      compter(d);
      recevoir(d.lignes);
    });
    src.addEventListener("fin", function (e) {
      var r = "";
      try { r = JSON.parse(e.data).raison; } catch (x) { r = ""; }
      fermer(r === "session" ? T("session fermée : recharger la page") : T("15 min de direct : arrêté pour ne pas l'oublier"));
      bReprendre.textContent = "▶ " + T("Continuer en direct");
    });
    src.onerror = function () {
      if (src && src.readyState === 2) { fermer(T("direct indisponible pour le moment")); bReprendre.textContent = T("Réessayer"); }
    };
  }
  function fermer(raison) {
    if (src) { src.close(); src = null; }
    arret = raison || "";
    // Onglet caché pendant une pause : la pause est gardée au retour (SPEC § 274).
    if (!arret && enPause) { return; }
    enPause = false;
    if (attente.length) { garder(attente); montrer(attente); attente = []; resumer(true); }
    if (bandeau) { bandeau.classList.remove("recu"); bandeau.classList.add("arrete"); }
    if (arret && etat) {
      if (titre) { titre.textContent = T("Arrêté"); }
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
      if (Date.now() - cacheLe > 30000) { fermer(""); } // personne ne regarde : les agents s'arrêtent
    }
  }
  bPause.addEventListener("click", function () {
    enPause = true;
    if (bandeau) { bandeau.classList.add("arrete"); }
    resumer(true); // résumé et tableau arrêtés au même endroit
    bPause.hidden = true; bReprendre.hidden = false;
    bReprendre.textContent = T("Reprendre");
    bReprendre.focus();
    texteEtat();
  });
  bReprendre.addEventListener("click", function () {
    if (enPause) {
      enPause = false;
      if (bandeau) { bandeau.classList.remove("arrete"); }
      var a = attente;
      attente = [];
      garder(a); montrer(a); resumer(true);
      bPause.hidden = false; bReprendre.hidden = true;
      texteEtat();
      return;
    }
    ouvrir();
  });
  if (bVider) {
    bVider.addEventListener("click", function () {
      gardees = []; attente = [];
      resumer(true);
      videEcran(T("écran vidé : les nouvelles requêtes s'affichent ici"));
      texteEtat();
    });
  }
  if (bCSV) { bCSV.addEventListener("click", exporter); }
  document.addEventListener("visibilitychange", verifier);
  setInterval(verifier, 2000);
  setInterval(texteEtat, 1000);
  verifier();
})();

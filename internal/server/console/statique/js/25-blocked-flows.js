// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/25-blocked-flows.js : flux bloqués en direct.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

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
  var zoom = page.querySelector('[data-carte-zoom]');
  var zone = zoom ? zoom.getAttribute('viewBox').split(' ').map(Number) : null;
  function dansZone(p) { return p[0] >= zone[0] && p[0] <= zone[0] + zone[2] && p[1] >= zone[1] && p[1] <= zone[1] + zone[3]; }
  var actifs = {}; // pays → éléments dessinés (un seul jeu par pays)
  var MAX_FIL = 6, VIE = 10000;

  function el(nom, attrs, parent) {
    var e = document.createElementNS(NS, nom);
    for (var k in attrs) e.setAttribute(k, attrs[k]);
    if (parent) parent.appendChild(e);
    return e;
  }
  function voyage(parent, chemin, duree, debut, rayon) {
    var c = el('circle', { r: rayon || 3.5, 'class': 'voyageur' }, parent);
    var a = el('animateMotion', { dur: duree, begin: debut || 'indefinite', fill: 'freeze', path: chemin }, c);
    try { a.beginElement(); } catch (e) { /* ancien navigateur : point immobile */ }
    setTimeout(function () { c.remove(); }, 2600);
  }
  function surCarte(ev) {
    if (!carte || !traits || !ev.pays || !centres[ev.pays]) return;
    // Un pays d'Europe se montre dans le zoom ; si vos pare-feu sont ailleurs,
    // le trait part quand même sur la grande carte (SPEC § 539).
    var p = centres[ev.pays], dedans = zone && dansZone(p), relie = !dedans || dansZone(maison);
    var ech = dedans && relie ? 2.3 : 1, ici = ech > 1 ? zoom : carte, couche = ech > 1 ? zoom.querySelector('[data-carte-traits]') : traits;
    // Le pays a un rond : c'est lui qui s'allume, son chiffre reste lisible.
    var rond = ici.querySelector('[data-rond="' + CSS.escape(ev.pays) + '"]'), c = rond && rond.querySelector('circle');
    var x = c ? Number(c.getAttribute('cx')) : p[0], y = c ? Number(c.getAttribute('cy')) : p[1];
    var mx = (x + maison[0]) / 2, my = Math.min(y, maison[1]) - Math.abs(x - maison[0]) * 0.25 - 12 / ech;
    // Entrant : du pays vers vos pare-feu ; sortant : de vos pare-feu vers le pays.
    var d = page.getAttribute('data-flux-sens') === 'sortant'
      ? 'M' + maison[0] + ' ' + maison[1] + ' Q' + mx + ' ' + my + ' ' + x + ' ' + y
      : 'M' + x + ' ' + y + ' Q' + mx + ' ' + my + ' ' + maison[0] + ' ' + maison[1];
    var deja = actifs[ev.pays];
    if (deja) { clearTimeout(deja.minuteur); deja.g.classList.remove('eteint'); }
    else {
      var g = el('g', {}, couche);
      el('path', { d: d, 'class': 'trait' }, g);
      if (!rond) {
        el('circle', { cx: x, cy: y, r: 11 / ech, 'class': 'halo' }, g);
        el('circle', { cx: x, cy: y, r: 4.5 / ech, 'class': 'source' }, g);
      }
      deja = actifs[ev.pays] = { g: g };
    }
    if (rond) rond.classList.add('vif');
    voyage(deja.g, d, '1.2s', '', 3.5 / ech);
    deja.minuteur = setTimeout(function () {
      deja.g.classList.add('eteint');
      if (rond) rond.classList.remove('vif');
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
      return e;
    }
    morceau('span', 'h', ev.heure);
    morceau('span', 'd', ev.drapeau || '');
    ecrireAdresse(morceau('code', '', ''), ev.ip, ev.fiche);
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
  // Direct refusé (trop de pages en direct, serveur qui redémarre) : le
  // navigateur abandonne pour de bon (readyState 2). La page le dit et
  // réessaie elle-même : 5 s, 10 s, 20 s… une minute au plus. Avant, elle
  // affichait « En direct » pour toujours (revue du 25/12).
  var source = null, fini = false, cacheLe = 0;
  var texteDirect = etat ? etat.lastChild.textContent : '', essais = 0, prochain = 0;
  function dire(texte, coupe) {
    if (!etat) return;
    etat.classList.toggle('coupe', coupe);
    if (etat.lastChild.textContent !== texte) etat.lastChild.textContent = texte;
  }
  function ouvrir() {
    if (source || fini || Date.now() < prochain) return;
    source = new EventSource(page.getAttribute('data-flux-direct'));
    source.addEventListener('open', function () { essais = 0; prochain = 0; dire(texteDirect, false); });
    source.addEventListener('error', function () {
      dire(T("Direct coupé : nouvel essai…"), true);
      if (!source || source.readyState !== 2) return; // le navigateur se reconnecte seul
      fermer();
      prochain = Date.now() + Math.min(60, 5 * Math.pow(2, essais)) * 1000;
      if (essais < 10) essais++;
    });
    source.addEventListener('fin', function (e) {
      fermer();
      fini = true;
      // « session » : session fermée ou compte désactivé (revue du 28/11).
      var r = ''; try { r = JSON.parse(e.data).raison; } catch (err) { r = ''; }
      var texte = r === 'session' ? T("Session fermée : recharger la page") : T("Direct arrêté (30 min) : recharger la page");
      dire(texte, true);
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


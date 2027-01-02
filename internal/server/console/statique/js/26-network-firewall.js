// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/26-network-firewall.js : « Mon réseau », choix d'un pare-feu, actions de masse, bande passante 15 min.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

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

  // Téléphone (SPEC § 548) : les trois colonnes tiennent dans la largeur de
  // l'écran. Même dessin, places resserrées ; les textes passent sur les
  // liens. Sans JavaScript : le grand dessin, à faire glisser.
  var X = [200, 494, 800], EPAIS = 12; // places posées par le serveur (flux_page.go)
  var zone = svg.parentElement, bloc = svg.closest('.flux-reseau');
  var etroit = window.matchMedia('(max-width: 640px)');
  var avant = [], largeur = 0;
  function poser(el, nom, val) {
    avant.push([el, nom, nom === 'data' ? el.data : el.getAttribute(nom)]);
    if (nom === 'data') el.data = val; else el.setAttribute(nom, val);
  }
  function defaire() {
    while (avant.length) {
      var a = avant.pop();
      if (a[1] === 'data') a[0].data = a[2]; else if (a[2] === null) a[0].removeAttribute(a[1]); else a[0].setAttribute(a[1], a[2]);
    }
    largeur = 0;
    bloc.classList.remove('serre', 'petit');
  }
  function resserrer() {
    if (!etroit.matches) { if (largeur) defaire(); return; }
    var style = getComputedStyle(zone);
    var l = Math.floor(zone.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight));
    if (l < 200 || l === largeur) return;
    defaire();
    largeur = l;
    bloc.classList.add('serre');
    bloc.classList.toggle('petit', l < 310); // très petit téléphone : lettres un peu plus petites
    var e = 8, places = [0, Math.round(l * (l < 310 ? 0.37 : 0.4)), l - e];
    // Un lien part du bord droit d'un bloc, arrive au bord gauche du suivant.
    function chemin(d) {
      var n = d.match(/-?[\d.]+/g).map(Number), x1 = n[0], i = Math.abs(x1 - X[0] - EPAIS) < 1 ? 0 : 1;
      var a = places[i] + e, b = places[i + 1], rang = 0;
      return d.replace(/-?[\d.]+/g, function (t) {
        if (rang++ % 2) return t;
        var x = Number(t);
        return Math.abs(x - x1) < 1 ? a : Math.abs(x - X[i + 1]) < 1 ? b : (a + b) / 2;
      });
    }
    poser(svg, 'viewBox', '0 0 ' + l + ' ' + svg.getAttribute('viewBox').split(' ')[3]);
    rubans.forEach(function (r) { poser(r, 'd', chemin(r.getAttribute('d'))); poser(r, 'data-centre', chemin(r.getAttribute('data-centre'))); });
    svg.querySelectorAll('text.col').forEach(function (t, i) { poser(t, 'x', i === 2 ? l : places[i]); });
    svg.querySelectorAll('g.noeud').forEach(function (g) {
      var bord = g.querySelector('rect.nd'), i = X.indexOf(Number(bord.getAttribute('x')));
      if (i < 0) return;
      poser(bord, 'x', places[i]);
      poser(bord, 'width', e);
      g.querySelectorAll('text').forEach(function (t) {
        poser(t, 'x', places[i]);
        poser(t, 'dx', i === 2 ? -7 : e + (i === 1 ? 11 : 7));
      });
      var fond = g.querySelector('.fond-pilule');
      if (!fond) return;
      var nom = g.querySelector('.lib').firstChild; // le nom seul, sans l'outil
      if (nom.data.length > 11) poser(nom, 'data', nom.data.slice(0, 10) + '…');
      poser(fond, 'x', places[i]);
      poser(fond, 'transform', 'translate(' + (e + 4) + ' -18)');
      var textes = [].map.call(g.querySelectorAll('text'), function (t) { return t.getComputedTextLength(); });
      poser(fond, 'width', Math.ceil(Math.max.apply(null, textes)) + 14);
    });
  }
  resserrer();
  window.addEventListener('resize', resserrer);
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
// Lignes cachées par « Filtrer ce tableau » (tr hidden, 08-table-sort.js) :
// jamais cochées par « tout cocher », et décochées quand le filtre les
// cache. Avant, « tout cocher » prenait aussi les machines invisibles et
// l'action de masse partait sur elles (revue du 17/12).
(function () {
  if (!document.querySelector('[data-barre-masse]')) return;
  function cachee(c) { var tr = c.closest('tr'); return !!(tr && tr.hidden); }
  // Barre cherchée à chaque fois : le bloc des machines se recharge tout seul.
  function compter() {
    var barre = document.querySelector('[data-barre-masse]');
    if (!barre) return;
    var nombre = barre.querySelector('[data-masse-nombre]');
    var n = document.querySelectorAll('input[data-masse]:checked').length;
    nombre.textContent = n ? mettre(n > 1 ? T("%d machines cochées") : T("%d machine cochée"), n) : T("Cocher des machines (présentation « Tableau »)");
    barre.classList.toggle('active', n > 0);
    // Rien de coché : barre cachée (SPEC § 265 ; avant, toujours là, au milieu du tableau).
    barre.classList.toggle('cachee', n === 0);
  }
  document.addEventListener('change', function (e) {
    var t = e.target;
    if (t.matches && t.matches('input[data-masse-tout]')) {
      var table = t.closest('table');
      table.querySelectorAll('input[data-masse]').forEach(function (c) { c.checked = t.checked && !cachee(c); });
    }
    if (t.matches && t.matches('input[data-masse], input[data-masse-tout]')) compter();
  });
  // Après chaque filtrage (l'écouteur du champ, posé par 08, passe avant
  // celui-ci qui est sur le document) : les lignes devenues cachées sont
  // décochées, le compte suit.
  document.addEventListener('input', function (e) {
    if (!e.target.matches || !e.target.matches('input.filtre-tableau')) return;
    var change = false;
    document.querySelectorAll('input[data-masse]:checked').forEach(function (c) {
      if (cachee(c)) { c.checked = false; change = true; }
    });
    if (change) compter();
  });
  document.addEventListener('mirador:fragment', compter);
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
    ilya.textContent = dureeTexte(s);
    barre.style.transform = "scaleX(" + Math.min(1, s / periode) + ")"; // CSSOM : permis par la CSP
  }
  document.addEventListener("mirador:fragment", function () { derniere = Date.now(); tic(); });
  setInterval(tic, 1000);
  tic();
})();


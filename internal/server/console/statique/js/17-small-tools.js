// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/17-small-tools.js : listes data-envoi-auto, onglet actif visible, aide de la page derrière « ? », longues aides repliées, lignes de logs semblables.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Liste qui envoie son formulaire dès qu'on choisit (data-envoi-auto) : le
// bouton reste pour un navigateur sans JavaScript.
document.addEventListener("change", function (ev) {
  var c = ev.target;
  if (c && c.hasAttribute && c.hasAttribute("data-envoi-auto") && c.form && (c.value || !c.required)) { c.form.submit(); }
});

// Bouton « Imprimer » (rapport du mois, SPEC § 405) : comme Ctrl+P.
document.addEventListener("click", function (ev) {
  if (ev.target.closest && ev.target.closest("[data-imprimer]")) { window.print(); }
});

// Recherche qui agit dès la frappe (data-envoi-frappe, SPEC § 249.8) : le
// formulaire part après 0,6 s sans frappe. Après le rechargement, le champ
// reprend le focus, curseur en fin de texte (on continue d'écrire). Entrée
// envoie tout de suite ; sans JavaScript, le bouton « Filtrer » reste.
(function () {
  var cle = "mirador-frappe";
  function reprendre() {
    var nom = null, brut = "", envoye = "";
    try {
      var memo = JSON.parse(sessionStorage.getItem(cle) || "null");
      sessionStorage.removeItem(cle);
      if (memo) { nom = memo.nom; brut = memo.texte; envoye = memo.envoye; }
    } catch (e) { return; }
    if (!nom) { return; }
    var c = document.querySelector("input[data-envoi-frappe][name='" + nom.replace(/[^a-z0-9_-]/gi, "") + "']");
    if (!c) { return; }
    c.focus();
    // Texte tel qu'il était tapé : le serveur enlève l'espace de fin, et la
    // suite se collait au mot (« pare feu » → « parefeu », SPEC § 274).
    if (brut && brut.trim() === c.value.trim()) { c.value = brut; }
    // Suite tapée pendant que la page arrivait : remise, puis cherchée.
    // Avant, ces lettres étaient perdues (revue du 25/12).
    else if (typeof envoye === "string" && envoye.trim() === c.value.trim()) { c.value = brut; planifier(c); }
    var n = c.value.length;
    try { c.setSelectionRange(n, n); } catch (e) { /* type search : sans effet sur certains navigateurs */ }
  }
  var parti = null; // { champ, texte envoyé } : la page suivante arrive
  function noter(c) {
    try { sessionStorage.setItem(cle, JSON.stringify({ nom: c.name, texte: c.value, envoye: parti ? parti.texte : c.value })); } catch (e) { /* stockage refusé : pas de reprise du focus */ }
  }
  function envoyer(c) {
    parti = { champ: c, texte: c.value };
    noter(c);
    c.form.submit();
  }
  var minuterie = 0;
  function planifier(c) {
    clearTimeout(minuterie);
    minuterie = setTimeout(function () {
      if (c.value.trim() === (parti ? parti.texte : c.defaultValue).trim()) { return; }
      envoyer(c);
    }, 600);
  }
  document.addEventListener("input", function (ev) {
    var c = ev.target;
    if (!c || !c.hasAttribute || !c.hasAttribute("data-envoi-frappe") || !c.form) { return; }
    if (parti && parti.champ === c) { noter(c); }
    planifier(c);
  });
  // Retour arrière (page gardée en mémoire) : plus rien en route.
  window.addEventListener("pageshow", function (ev) { if (ev.persisted) { parti = null; } });
  // Entrée : envoi tout de suite (utile quand le formulaire a deux champs
  // de texte : sans bouton, le navigateur n'envoie pas seul).
  document.addEventListener("keydown", function (ev) {
    var c = ev.target;
    if (ev.key !== "Enter" || !c || !c.hasAttribute || !c.hasAttribute("data-envoi-frappe") || !c.form) { return; }
    ev.preventDefault();
    clearTimeout(minuterie);
    envoyer(c);
  });
  reprendre();
})();

// Téléphone : l'onglet actif d'une ligne d'onglets qui défile de côté est
// amené dans l'écran (audit du 19/11 : onglets sur une seule ligne).
// Fondu sur le bord qui cache encore des onglets (retour du 20/11).
(function () {
  // Rangées qui défilent au doigt sur téléphone (pastilles : SPEC § 342).
  var DEFILE = ".onglets, .segment, .liens-fiche, .rangee-defile, .kpis, .cases-etat, .resume-sauvegardes, .cases-taches, .maj-kpi, .flux-cases, .puces-systemes, .sommaire-tableau";
  function bords(nav) {
    var reste = nav.scrollWidth - nav.clientWidth;
    nav.classList.toggle("plus-g", reste > 2 && nav.scrollLeft > 2);
    nav.classList.toggle("plus-d", reste > 2 && nav.scrollLeft < reste - 2);
  }
  document.querySelectorAll(DEFILE).forEach(function (nav) {
    var a = nav.querySelector(".actif, [aria-current]");
    if (a && nav.scrollWidth > nav.clientWidth) {
      nav.scrollLeft = Math.max(0, a.offsetLeft - nav.offsetLeft - (nav.clientWidth - a.offsetWidth) / 2);
    }
    bords(nav);
    nav.addEventListener("scroll", function () { bords(nav); }, { passive: true });
  });
  function tous() { document.querySelectorAll(DEFILE).forEach(bords); }
  window.addEventListener("resize", tous);
  document.addEventListener("mirador:fragment", tous); // bloc rechargé : le fondu revient (SPEC § 527)
})();

// Téléphone : cartes déjà réglées repliées à l'ouverture (SPEC § 342), sauf
// si l'adresse de la page vise leur contenu. Sans JavaScript : ouvertes.
(function () {
  if (!window.matchMedia || !window.matchMedia("(max-width: 640px)").matches) { return; }
  var cible = location.hash.length > 1 ? document.getElementById(location.hash.slice(1)) : null;
  document.querySelectorAll("details[data-ferme-tel]").forEach(function (d) {
    if (!cible || !d.contains(cible)) { d.open = false; }
  });
})();

// Téléphone : longues aides (plus de 140 caractères) repliées sur deux
// lignes, avec « Lire la suite » : les données arrivent dès le premier
// écran (audit du 19/11). « Sans aides » (menu) les cache toujours toutes.
(function () {
  if (!window.matchMedia || !window.matchMedia("(max-width: 640px)").matches) { return; }
  // Explication de la page (premier long paragraphe avant les données) :
  // cachée derrière un « ? » à côté du titre (SPEC § 362).
  function derriereTitre(el) {
    var h1 = document.querySelector("main h1"), carte = document.querySelector("main .carte");
    if (!h1 || el.parentElement.tagName !== "MAIN" || document.querySelector(".bouton-aide-page") || el.querySelector(".pastille, form")
      || !(h1.compareDocumentPosition(el) & 4) || (carte && !(el.compareDocumentPosition(carte) & 4))) { return false; }
    var ligne = document.createElement("div"), b = document.createElement("button");
    ligne.className = "titre-aide";
    h1.parentElement.insertBefore(ligne, h1);
    ligne.appendChild(h1);
    b.type = "button";
    b.className = "secondaire bouton-aide-page";
    b.textContent = "?";
    b.setAttribute("aria-label", T("Aide de la page"));
    b.setAttribute("aria-expanded", "false");
    el.classList.add("aide-page");
    b.addEventListener("click", function () {
      b.setAttribute("aria-expanded", el.classList.toggle("ouverte") ? "true" : "false");
    });
    ligne.appendChild(b);
    return true;
  }
  // Aides, et paragraphes d'introduction posés directement sous le titre.
  var depliees = {}; // aides ouvertes : le restent si le bloc est rechargé (SPEC § 531)
  function plier() {
    document.querySelectorAll("main .aide, main > p.sous, main > p:not([class])").forEach(function (el) {
      if (el.aideVue) { return; }
      el.aideVue = true;
      if (el.parentElement.closest(".aide") || el.closest("form, table, details") || el.textContent.trim().length <= 140) { return; }
      if (el.hasAttribute("data-donnees")) { return; } // des données, pas une aide
      if (derriereTitre(el)) { return; }
      var cle = el.textContent.trim(), deja = !!depliees[cle];
      el.classList.toggle("aide-repliee", !deja);
      var b = document.createElement("button");
      b.type = "button";
      b.className = "lien lire-suite";
      b.textContent = deja ? T("Réduire") : T("Lire la suite");
      b.setAttribute("aria-expanded", deja ? "true" : "false");
      b.addEventListener("click", function () {
        var ouvert = el.classList.toggle("aide-repliee") === false;
        depliees[cle] = ouvert;
        b.textContent = ouvert ? T("Réduire") : T("Lire la suite");
        b.setAttribute("aria-expanded", ouvert ? "true" : "false");
      });
      el.insertAdjacentElement("afterend", b);
    });
  }
  plier();
  document.addEventListener("mirador:fragment", plier);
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


// Logs : coloration des messages (SPEC § 234). La case « Coloration »
// (retenue par ce navigateur) la coupe sur tous les tableaux de logs de la
// page, mode direct compris ; sans JavaScript, les couleurs restent.
(function () {
  var cle = "mirador-logs-couleurs", caseC = document.querySelector("[data-coloration-logs]"), couleurs = true;
  try { couleurs = window.localStorage.getItem(cle) !== "0"; } catch (e) { /* stockage refusé */ }
  function appliquer() {
    document.querySelectorAll("[data-logs-table]").forEach(function (t) { t.classList.toggle("sans-couleurs", !couleurs); });
  }
  appliquer();
  if (caseC) {
    caseC.checked = couleurs;
    caseC.addEventListener("change", function () {
      couleurs = caseC.checked;
      appliquer();
      try { window.localStorage.setItem(cle, couleurs ? "1" : "0"); } catch (e) { /* rien */ }
    });
  }
})();

// Notifications (SPEC § 262). Une ancre qui vise un bloc repliable ou un
// canal (#destinataires, #canal-application depuis « Mon compte ») l'ouvre.
// Adresse qui vise un bloc replié (« Modifier » d'une sonde : #modifier) :
// il s'ouvre, sur toutes les pages (SPEC § 340).
(function () {
  function ouvrirCible() {
    var c = window.location.hash.length > 1 ? document.getElementById(window.location.hash.slice(1)) : null;
    if (c && c.tagName === "DETAILS" && !c.open) { c.open = true; c.scrollIntoView(); }
  }
  ouvrirCible();
  window.addEventListener("hashchange", ouvrirCible);
})();

// Dans une carte « Ajouter un canal », la première saisie coche « Actif »
// (sauf si la case a déjà été touchée) : régler un canal, c'est vouloir s'en servir.
(function () {
  var forme = document.getElementById("form-notif");
  if (!forme) { return; }
  function ouvrirAncre() {
    var ancre = window.location.hash.slice(1);
    try { ancre = decodeURIComponent(ancre); } catch (e) { /* ancre gardée brute */ }
    var c = ancre ? document.getElementById(ancre) : null;
    if (!c) { return; }
    var d = c.tagName === "DETAILS" ? c : c.querySelector("details.reglage-canal");
    var liste = c.closest("details.ajout-canaux");
    if (liste) { liste.open = true; }
    if (d) { d.open = true; }
    if (d || liste) { c.scrollIntoView(); }
  }
  ouvrirAncre();
  window.addEventListener("hashchange", ouvrirAncre);
  forme.querySelectorAll(".carte-ajout").forEach(function (carte) {
    var actif = carte.querySelector("[data-actif-canal]"), touchee = false;
    if (!actif) { return; }
    actif.addEventListener("change", function () { touchee = true; });
    carte.addEventListener("input", function (e) {
      if (touchee || actif.checked || e.target === actif || e.target.type === "checkbox") { return; }
      actif.checked = true;
      touchee = true;
      actif.dispatchEvent(new Event("change", { bubbles: true }));
    });
  });
})();

// Formulaire d'une sonde (ajout « À la main » et « Modifier la sonde »,
// SPEC § 264). Le type choisi (boutons, ou champ caché sur la page
// d'ajout) n'affiche que ses champs (data-types) : les
// autres sont cachés et désactivés (non envoyés). Le texte d'aide de la
// cible et du contenu suit le type. Nom vide : rempli d'après l'hôte de la cible (on
// s'arrête dès qu'on le touche). Sans JavaScript, tout reste affiché.
(function () {
  document.querySelectorAll("[data-champs-sonde]").forEach(function (bloc) {
    var cible = bloc.querySelector('input[name="cible"]');
    var nom = bloc.querySelector('input[name="nom"]');
    var nomTouche = nom && nom.value !== "";
    function typeChoisi() {
      var r = bloc.querySelector('input[name="type"]:checked, input[name="type"][type="hidden"]');
      return r ? r.value : "http";
    }
    function appliquer() {
      var t = typeChoisi();
      bloc.querySelectorAll("[data-types]").forEach(function (el) {
        var vu = el.getAttribute("data-types").split(" ").indexOf(t) >= 0;
        el.hidden = !vu;
        if (el.tagName === "SPAN") { return; }
        el.querySelectorAll("input, select").forEach(function (c) { c.disabled = !vu; });
        if (el.tagName === "INPUT") { el.disabled = !vu; }
      });
      bloc.querySelectorAll("input[data-ph-" + t + "]").forEach(function (c) { c.placeholder = c.getAttribute("data-ph-" + t); });
    }
    function hote(v) {
      v = v.trim().replace(/^[a-z]+:\/\//i, "");
      v = v.split("/")[0].split("?")[0];
      if (v.charAt(0) === "[") { return v.slice(1, v.indexOf("]")); }
      if ((v.match(/:/g) || []).length === 1) { v = v.split(":")[0]; }
      return v.slice(0, 48);
    }
    bloc.addEventListener("change", function (e) { if (e.target.name === "type") { appliquer(); } });
    if (nom && cible) {
      nom.addEventListener("input", function () { nomTouche = nom.value !== ""; });
      cible.addEventListener("input", function () { if (!nomTouche) { nom.value = hote(cible.value); } });
    }
    appliquer();
  });
})();

// Réglages d'une tâche (SPEC § 266) : le champ « Minutes » ne sert que pour
// « toutes les… (min) » ; caché sinon. Sans JavaScript, il reste visible.
(function () {
  function appliquer(choix) {
    var bloc = choix.closest(".reglages-tache");
    var minutes = bloc && bloc.querySelector("[data-minutes]");
    if (minutes) { minutes.hidden = choix.value !== "autre"; }
  }
  function tout() { document.querySelectorAll("select[data-periode]").forEach(appliquer); }
  document.addEventListener("change", function (e) {
    if (e.target.matches && e.target.matches("select[data-periode]")) { appliquer(e.target); }
  });
  document.addEventListener("mirador:fragment", tout);
  tout();
})();

// Réglages › Fonctions (SPEC § 283) : les anciens liens et favoris vers les
// blocs partis de Réglages › Interface (l'ancre n'arrive pas au serveur).
(function () {
  if (window.location.pathname === "/settings/interface" && /^#(modules|geoip|cve|explorer)$/.test(window.location.hash)) {
    window.location.replace("/settings/features" + window.location.hash);
  }
})();

// Tableau à cases (SPEC § 323) : « tout cocher » (data-cocher-tout) ne prend
// que les lignes visibles ; une ligne cachée par « Filtrer ce tableau » est
// décochée. Sans JavaScript, cocher une par une.
document.addEventListener("change", function (e) {
  var c = e.target;
  if (!c.matches || !c.matches("input[data-cocher-tout]")) { return; }
  // Par hébergeur (SPEC § 328) : la case du titre prend tout le groupe.
  (c.closest("summary") ? c.closest("details") : c.closest("table")).querySelectorAll("input[data-cocher]").forEach(function (x) { var l = x.closest("tr"); x.checked = c.checked && !(l && l.hidden); });
});
document.addEventListener("input", function (e) {
  if (!e.target.matches || !e.target.matches("input.filtre-tableau")) { return; }
  document.querySelectorAll("input[data-cocher]:checked").forEach(function (x) { var l = x.closest("tr"); if (l && l.hidden) { x.checked = false; } });
});
// Barre d'actions sous une liste à cases (data-compte-coches, SPEC § 455) :
// combien de cochées, et la barre s'allume. À l'ouverture aussi : le
// navigateur remet les cases cochées au retour sur la page.
(function () {
  function compter(barre) {
    // form.elements : aussi les cases posées hors du formulaire (attribut form, SPEC § 536).
    var n = Array.prototype.filter.call(barre.closest("form").elements, function (x) { return x.checked && x.hasAttribute("data-cocher"); }).length, texte = barre.querySelector("[data-coches]");
    barre.classList.toggle("active", n > 0);
    texte.hidden = n === 0;
    texte.textContent = n + " " + (n > 1 ? T("cochées") : T("cochée"));
  }
  function toutes() { document.querySelectorAll("[data-compte-coches]").forEach(compter); }
  document.addEventListener("change", function (e) { if (e.target.matches && e.target.matches("input[data-cocher], input[data-cocher-tout]")) { toutes(); } });
  document.addEventListener("input", function (e) { if (e.target.matches && e.target.matches("input.filtre-tableau")) { toutes(); } }); // après le décochage juste au-dessus
  window.addEventListener("pageshow", toutes);
  document.addEventListener("mirador:fragment", toutes); // bloc remplacé : barre neuve
  // « Tout décocher » (Cybersécurité) : aussi les cases des titres de groupe.
  document.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-tout-decocher]");
    if (!b) { return; }
    e.preventDefault();
    Array.prototype.forEach.call(b.form.elements, function (x) { if (x.hasAttribute("data-cocher")) { x.checked = false; } });
    document.querySelectorAll("input[data-cocher-tout]").forEach(function (x) { x.checked = false; });
    toutes();
  });
})();

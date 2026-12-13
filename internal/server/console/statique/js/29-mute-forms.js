// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/29-mute-forms.js : silences et maintenances, durées rapides et aperçu de la cible.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Silences et maintenances (SPEC § 215). Sans script, tout marche aussi :
// le serveur fabrique la cible et refuse ce qui ne va pas.
//  - data-duree-rapide="4h" : met la durée et vide « Jusqu'à » ;
//  - form[data-apercu="silence|maintenance|inhibition"] : à chaque changement de la
//    cible, le serveur dit quelles alertes en cours elle toucherait
//    (GET /mute/preview, lecture seule) ; en mode « listes », la cible
//    fabriquée est recopiée dans le champ du mode avancé.
(function () {
  document.addEventListener("click", function (e) {
    var b = e.target.closest && e.target.closest("[data-duree-rapide]");
    if (!b || !b.form) { return; }
    var f = b.form;
    if (f.elements.duree) { f.elements.duree.value = b.getAttribute("data-duree-rapide"); }
    if (f.elements.fin) { f.elements.fin.value = ""; }
  });

  // Champs de la cible envoyés à l'aperçu (rien d'autre du formulaire).
  var champs = ["mode_cible", "c_regle", "c_machines", "c_machines_texte", "c_etq", "c_val", "selecteur", "cible",
    // Inhibition (SPEC § 216).
    "i_source", "i_regle", "i_grav", "i_egales", "i_autres", "source", "egales"];

  function afficher(zone, d) {
    zone.textContent = "";
    zone.hidden = false;
    zone.classList.toggle("erreur", !!d.erreur);
    if (d.erreur) { zone.textContent = d.erreur; return; }
    [[T("Source :"), d.source], [T("Cible :"), d.cible], [T("Étiquettes égales :"), d.egales]].forEach(function (x) {
      if (!x[1]) { return; }
      var p = document.createElement("div");
      p.appendChild(document.createTextNode(x[0] + " "));
      var c = document.createElement("code");
      c.textContent = x[1];
      p.appendChild(c);
      zone.appendChild(p);
    });
    var t = document.createElement("div");
    t.textContent = d.texte || "";
    zone.appendChild(t);
    if (d.alertes && d.alertes.length) {
      var ul = document.createElement("ul");
      d.alertes.forEach(function (a) {
        var li = document.createElement("li");
        // Lien interne seulement (jamais une adresse complète).
        if (/^\/alerts\/\d+$/.test(a.lien)) {
          var l = document.createElement("a");
          l.href = a.lien;
          l.textContent = a.texte;
          li.appendChild(l);
        } else {
          li.textContent = a.texte;
        }
        ul.appendChild(li);
      });
      if (d.plus) {
        var li = document.createElement("li");
        li.textContent = d.plus;
        ul.appendChild(li);
      }
      zone.appendChild(ul);
    }
  }

  function apercu(f) {
    var zone = f.querySelector(".apercu-sourdine");
    if (!zone) { return; }
    var p = new URLSearchParams();
    p.append("pour", f.getAttribute("data-apercu"));
    new FormData(f).forEach(function (v, k) {
      if (champs.indexOf(k) >= 0) { p.append(k, v); }
    });
    var simple = f.querySelector('input[name="mode_cible"][value="simple"]');
    simple = !!(simple && simple.checked);
    var n = (f._apercuN = (f._apercuN || 0) + 1); // seule la dernière réponse compte
    fetch("/mute/preview?" + p.toString(), { headers: { "X-Requested-With": "mirador" }, credentials: "same-origin" })
      .then(function (r) { return r.ok ? r.json() : { erreur: T("Aperçu indisponible") }; })
      .then(function (d) {
        if (n !== f._apercuN) { return; }
        afficher(zone, d);
        // Mode listes : la cible fabriquée sert de point de départ au mode
        // avancé (on peut basculer et l'ajuster à la main).
        var libre = f.elements.selecteur || f.elements.cible;
        if (simple && d.cible && libre) { libre.value = d.cible; }
        if (simple && d.source && f.elements.source) {
          f.elements.source.value = d.source;
          if (f.elements.egales) { f.elements.egales.value = d.egales || ""; }
        }
      })
      .catch(function () { if (n === f._apercuN) { afficher(zone, { erreur: T("Aperçu indisponible") }); } });
  }

  var attente = null;
  function plusTard(f) {
    window.clearTimeout(attente);
    attente = window.setTimeout(function () { apercu(f); }, 400);
  }
  function surChangement(e) {
    var el = e.target;
    // Sélecteur de machines (SPEC § 216) : prévient par un événement « change » sur sa boîte.
    var f = el && (el.form || (el.closest && el.matches("[data-choix-machines]") && el.closest("form")));
    if (!f || !f.hasAttribute("data-apercu")) { return; }
    if (el.form && champs.indexOf(el.name) < 0) { return; }
    plusTard(f);
  }
  document.addEventListener("change", surChangement);
  document.addEventListener("input", surChangement);

  // Formulaire ouvert (modification, depuis une alerte) : aperçu tout de
  // suite ; sinon à l'ouverture du formulaire.
  document.querySelectorAll("form[data-apercu]").forEach(function (f) {
    var d = f.closest("details");
    if (!d || d.open) { apercu(f); return; }
    d.addEventListener("toggle", function () { if (d.open) { apercu(f); } }, { once: true });
  });
})();

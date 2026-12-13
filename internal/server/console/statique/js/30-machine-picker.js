// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/30-machine-picker.js : sélecteur de machines pour un grand parc.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Sélecteur de machines commun (SPEC § 216) : [data-choix-machines].
//  - Puces : valeurs choisies (cases cochées, envoyées avec le formulaire) ;
//    décocher une puce la retire.
//  - Recherche : GET /data/machine-search (nom, site, groupe ; 50 au plus),
//    lancée au premier clic dans le champ puis à chaque frappe.
//  - Cocher un résultat l'ajoute en puce ; « Tout cocher » ajoute les
//    résultats affichés ; data-raccourcis : bouton « tout le site X » /
//    « tout le groupe Y » quand ce filtre est choisi ; data-un : une seule
//    valeur (en choisir une remplace l'autre).
// Sans script, le champ « coller des noms » suffit (le serveur lit les deux).
(function () {
  function el(tag, cls, texte) {
    var e = document.createElement(tag);
    if (cls) { e.className = cls; }
    if (texte !== undefined) { e.textContent = texte; }
    return e;
  }

  function init(boite) {
    var nom = boite.getAttribute("data-nom");
    var un = boite.hasAttribute("data-un");
    var raccourcis = boite.hasAttribute("data-raccourcis");
    var puces = boite.querySelector("[data-cm-puces]");
    var vide = boite.querySelector("[data-cm-vide]");
    var outils = boite.querySelector("[data-cm-outils]");
    var champ = boite.querySelector("[data-cm-q]");
    var selSite = boite.querySelector("[data-cm-site]");
    var selGroupe = boite.querySelector("[data-cm-groupe]");
    var zone = boite.querySelector("[data-cm-resultats]");
    var listesLues = false, attente = null, numero = 0;
    outils.hidden = false;

    function valeurs() {
      return Array.prototype.map.call(puces.querySelectorAll('input[type="checkbox"]'), function (c) { return c.value; });
    }
    function majVide() {
      vide.hidden = puces.querySelector("input:checked") !== null;
      // Formulaire qui écoute ses champs (aperçu des silences) : prévenu.
      boite.dispatchEvent(new Event("change", { bubbles: true }));
    }
    function ajouter(valeur, texte) {
      if (valeurs().indexOf(valeur) >= 0) { return; }
      if (un) { puces.textContent = ""; }
      var l = el("label", "choix-m-puce");
      var c = el("input");
      c.type = "checkbox"; c.name = nom; c.value = valeur; c.checked = true;
      l.appendChild(c);
      l.appendChild(document.createTextNode(" "));
      l.appendChild(el("span", "", texte || valeur));
      puces.appendChild(l);
      majVide();
    }
    function retirer(valeur) {
      puces.querySelectorAll('input[type="checkbox"]').forEach(function (c) {
        if (c.value === valeur) { c.closest("label").remove(); }
      });
      majVide();
    }
    // Puce décochée : retirée (rien n'est envoyé pour elle).
    puces.addEventListener("change", function (e) {
      if (e.target.matches('input[type="checkbox"]') && !e.target.checked) {
        e.target.closest("label").remove();
        majVide();
        afficherCoches();
      }
    });

    function remplirListes(d) {
      if (listesLues) { return; }
      listesLues = true;
      (d.sites || []).forEach(function (s) {
        var o = el("option", "", mettre(T("%s (%d)"), s.nom, s.nb)); o.value = s.nom; selSite.appendChild(o);
      });
      (d.groupes || []).forEach(function (g) {
        var o = el("option", "", mettre(T("%s (%d)"), g.nom, g.nb)); o.value = g.nom; selGroupe.appendChild(o);
      });
      selSite.hidden = !(d.sites || []).length;
      selGroupe.hidden = !(d.groupes || []).length;
    }
    function afficherCoches() {
      var v = valeurs();
      zone.querySelectorAll("input[data-cm-valeur]").forEach(function (c) {
        c.checked = v.indexOf(c.getAttribute("data-cm-valeur")) >= 0;
      });
    }
    function bouton(texte, action) {
      var b = el("button", "secondaire petit", texte);
      b.type = "button";
      b.addEventListener("click", action);
      return b;
    }
    function afficher(d) {
      remplirListes(d);
      zone.textContent = "";
      zone.hidden = false;
      var tete = el("div", "choix-m-tete");
      tete.appendChild(el("span", "doux", d.total > d.machines.length ?
        mettre(T("%d trouvées sur %d, les %d premières :"), d.total, d.parc, d.machines.length) :
        mettre(T("%d trouvée(s) sur %d"), d.total, d.parc)));
      if (!un && d.machines.length > 1) {
        tete.appendChild(bouton(mettre(T("Tout cocher (%d)"), d.machines.length), function () {
          d.machines.forEach(function (m) { ajouter(m.nom); });
          afficherCoches();
        }));
      }
      if (raccourcis && selSite.value) {
        tete.appendChild(bouton(mettre(T("+ tout le site %s"), selSite.value), function () {
          ajouter("site:" + selSite.value, mettre(T("site %s"), selSite.value));
        }));
      }
      if (raccourcis && selGroupe.value) {
        tete.appendChild(bouton(mettre(T("+ tout le groupe %s"), selGroupe.value), function () {
          ajouter("groupe:" + selGroupe.value, mettre(T("groupe %s"), selGroupe.value));
        }));
      }
      zone.appendChild(tete);
      var liste = el("div", "choix-m-liste");
      d.machines.forEach(function (m) {
        var l = el("label", "case");
        var c = el("input");
        c.type = "checkbox";
        c.setAttribute("data-cm-valeur", m.nom); // sans nom : jamais envoyée
        c.addEventListener("change", function () { if (c.checked) { ajouter(m.nom); } else { retirer(m.nom); } afficherCoches(); });
        l.appendChild(c);
        l.appendChild(document.createTextNode(" " + m.nom));
        var info = [m.site, m.groupe].filter(Boolean).join(" · ");
        if (info) { l.appendChild(el("small", "doux", " " + info)); }
        liste.appendChild(l);
      });
      zone.appendChild(liste);
      afficherCoches();
    }
    function chercher() {
      var p = new URLSearchParams({ q: champ.value.trim(), site: selSite.value, groupe: selGroupe.value });
      var n = ++numero; // seule la dernière réponse compte
      fetch("/data/machine-search?" + p.toString(), { headers: { "X-Requested-With": "mirador" }, credentials: "same-origin" })
        .then(function (r) { return r.ok ? r.json() : null; })
        .then(function (d) {
          if (n !== numero) { return; }
          if (!d) { zone.hidden = false; zone.textContent = T("Recherche indisponible"); return; }
          afficher(d);
        })
        .catch(function () { if (n === numero) { zone.hidden = false; zone.textContent = T("Recherche indisponible"); } });
    }
    function plusTard() {
      window.clearTimeout(attente);
      attente = window.setTimeout(chercher, 250);
    }
    champ.addEventListener("focus", function () { if (zone.hidden) { chercher(); } });
    champ.addEventListener("input", plusTard);
    // Entrée : pas d'envoi du formulaire ; un seul résultat → choisi.
    champ.addEventListener("keydown", function (e) {
      if (e.key !== "Enter") { return; }
      e.preventDefault();
      var r = zone.querySelectorAll("input[data-cm-valeur]");
      if (r.length === 1) { ajouter(r[0].getAttribute("data-cm-valeur")); afficherCoches(); champ.select(); }
    });
    selSite.addEventListener("change", chercher);
    selGroupe.addEventListener("change", chercher);
    // Les filtres ne sont pas des champs du formulaire (rien d'envoyé).
    [champ, selSite, selGroupe].forEach(function (x) { x.removeAttribute("name"); });
  }

  document.querySelectorAll("[data-choix-machines]").forEach(init);
})();

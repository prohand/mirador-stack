// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/04-dashboard-editor.js : éditeur de tableaux : liste data-envoyer, glisser-déposer, vérification des requêtes.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Liste qui s'envoie seule quand on la change (data-envoyer) : largeur d'un
// panneau dans l'éditeur de tableaux.
document.addEventListener("change", function (e) {
  var s = e.target.closest("[data-envoyer]");
  if (s && s.form) { if (s.form.requestSubmit) { s.form.requestSubmit(); } else { s.form.submit(); } }
});

// Éditeur de tableaux : glisser-déposer des panneaux (d'une rangée à
// l'autre) et des rangées (par leur poignée). Au lâcher, le nouvel ordre est
// envoyé par un formulaire ordinaire (jeton CSRF compris) : le serveur
// vérifie que chaque rangée et chaque panneau y sont une fois et une seule.
(function () {
  var ed = document.querySelector("[data-editeur]");
  var form = document.getElementById("form-ordre");
  if (!ed || !form) { return; }
  var glisse = null, type = "", bouge = false, depart = null;
  ed.addEventListener("dragstart", function (e) {
    var el = e.target.closest ? e.target.closest("[data-glisser]") : null;
    if (!el) { return; }
    type = el.getAttribute("data-glisser");
    glisse = type === "rangee" ? el.closest(".ed-rangee") : el;
    glisse.classList.add("glisse");
    bouge = false;
    depart = { parent: glisse.parentNode, suivant: glisse.nextSibling, vide: null, zone: null };
    e.dataTransfer.effectAllowed = "move";
    try { e.dataTransfer.setData("text/plain", "mirador"); } catch (x) { /* rien */ }
  });
  ed.addEventListener("dragover", function (e) {
    if (!glisse) { return; }
    e.preventDefault();
    if (type === "panneau") {
      var zone = e.target.closest("[data-zone]");
      if (!zone) { return; }
      var cible = e.target.closest("[data-glisser=panneau]");
      if (cible && cible !== glisse) {
        var b = cible.getBoundingClientRect();
        zone.insertBefore(glisse, e.clientX < b.left + b.width / 2 ? cible : cible.nextSibling);
        bouge = true;
      } else if (!cible && glisse.parentNode !== zone) {
        var vide = zone.querySelector(".vide");
        if (vide) { retablirVide(); depart.vide = vide; depart.zone = zone; vide.remove(); }
        zone.appendChild(glisse);
        bouge = true;
      }
    } else {
      var r = e.target.closest(".ed-rangee");
      if (!r || r === glisse) { return; }
      var br = r.getBoundingClientRect();
      ed.insertBefore(glisse, e.clientY < br.top + br.height / 2 ? r : r.nextSibling);
      bouge = true;
    }
  });
  // « Rangée vide » enlevé au passage : remis si le panneau n'y reste pas.
  function retablirVide() {
    if (depart.vide && !depart.zone.querySelector("[data-glisser=panneau]:not(.glisse)")) { depart.zone.appendChild(depart.vide); }
    depart.vide = null;
  }
  // Échap, ou lâché hors de la page : tout revient à sa place et rien n'est
  // envoyé. Avant, l'ordre survolé était enregistré (revue du 25/12).
  function annuler() {
    if (!glisse) { return; }
    glisse.classList.remove("glisse");
    if (bouge) { depart.parent.insertBefore(glisse, depart.suivant); retablirVide(); }
    glisse = null;
  }
  function finir() {
    if (!glisse) { return; }
    glisse.classList.remove("glisse");
    glisse = null;
    if (!bouge) { return; }
    var blocs = [];
    ed.querySelectorAll(".ed-rangee").forEach(function (r) {
      var ids = [];
      r.querySelectorAll("[data-glisser=panneau]").forEach(function (p) { ids.push(p.getAttribute("data-id")); });
      blocs.push(r.getAttribute("data-rangee") + ":" + ids.join(","));
    });
    form.elements.ordre.value = blocs.join("|");
    noterPlace(ed);
    attentePage.partir();
    form.submit();
  }
  // Lâché à côté de l'éditeur mais dans la page : l'ordre affiché est gardé.
  document.addEventListener("dragover", function (e) { if (glisse) { e.preventDefault(); } });
  document.addEventListener("drop", function (e) { if (glisse) { e.preventDefault(); finir(); } });
  ed.addEventListener("dragend", annuler); // après « drop » : plus rien à faire
})();

// Éditeur de panneau : vérification en direct des requêtes (erreur en
// français, séries, exemple, explication, étiquettes cliquables pour la
// légende, unité proposée) et assistant « sans PromQL ». Tout ce qui vient
// du serveur est inséré comme TEXTE (textContent), jamais comme HTML.
(function () {
  var csrf = document.body.getAttribute("data-csrf") || "";
  function poster(url, donnees) {
    return fetch(url, { method: "POST", body: new URLSearchParams(donnees), credentials: "same-origin",
      headers: { "X-CSRF": csrf, "X-Requested-With": "mirador" } })
      .then(function (r) { return r.json(); });
  }
  function el(tag, classe, texte) {
    var e = document.createElement(tag);
    if (classe) { e.className = classe; }
    if (texte) { e.textContent = texte; }
    return e;
  }
  function remplir(select, valeurs, vide) {
    select.textContent = "";
    var o = el("option", "", vide); o.value = ""; select.appendChild(o);
    valeurs.forEach(function (v) { var x = el("option", "", v); x.value = v; select.appendChild(x); });
  }
  var minuteurs = {};
  // numeros : numéro de la dernière demande, par ligne de requête. Seule la
  // réponse à la plus récente compte : une réponse lente à une ancienne
  // saisie n'écrase plus le résultat de la nouvelle (même méthode que
  // 29-mute-forms.js et 30-machine-picker.js ; revue du 17/12).
  var numeros = {};
  function verifier(ta) {
    var i = ta.getAttribute("data-ligne");
    var aide = document.querySelector('[data-aide="' + i + '"]');
    if (!aide) { return; }
    var n = numeros[i] = (numeros[i] || 0) + 1;
    var expr = ta.value.trim();
    if (!expr) { aide.textContent = ""; return; }
    var champUnite = ta.form && ta.form.elements.unite;
    poster(ta.getAttribute("data-verifier"), { expr: expr, unite: champUnite ? champUnite.value : "" }).then(function (r) {
      if (n !== numeros[i]) { return; } // réponse dépassée
      aide.textContent = "";
      if (!r.ok) {
        aide.appendChild(el("p", "erreur-texte", "✕ " + (r.erreur || T("requête refusée"))));
        if (r.explication) { aide.appendChild(el("p", "explication", r.explication)); }
        return;
      }
      aide.appendChild(el("p", "ok-texte", "✓ " + mettre(T("%d série(s)"), r.series) + (r.exemple ? " · " + mettre(T("exemple : %s"), r.exemple) : "")));
      if (r.explication) { aide.appendChild(el("p", "explication", r.explication)); }
      if (r.etiquettes && r.etiquettes.length) {
        var p = el("p", "etiquettes", T("Légende :") + " ");
        var leg = ta.form.elements["legende" + i];
        r.etiquettes.forEach(function (e) {
          var b = el("button", "puce-etiquette", e.nom);
          b.type = "button";
          b.title = mettre(T("Ajouter %s à la légende (ex. %s)"), "{{" + e.nom + "}}", e.valeurs.join(", "));
          b.addEventListener("click", function () {
            if (leg) { leg.value = (leg.value ? leg.value + " " : "") + "{{" + e.nom + "}}"; }
          });
          p.appendChild(b);
        });
        aide.appendChild(p);
      }
      if (r.unite && champUnite && champUnite.value !== r.unite) {
        var u = el("p", "unite-proposee", mettre(T("Unité proposée : %s"), r.unite_nom || r.unite) + " ");
        var bu = el("button", "secondaire petit", T("Appliquer"));
        bu.type = "button";
        bu.addEventListener("click", function () { champUnite.value = r.unite; verifier(ta); });
        u.appendChild(bu);
        aide.appendChild(u);
      }
    }).catch(function () { if (n === numeros[i]) { aide.textContent = T("Vérification impossible (connexion ?)"); } });
  }
  document.querySelectorAll("textarea[data-verifier]").forEach(function (ta) {
    var i = ta.getAttribute("data-ligne");
    ta.addEventListener("input", function () {
      clearTimeout(minuteurs[i]);
      minuteurs[i] = setTimeout(function () { verifier(ta); }, 700);
    });
    if (ta.value.trim()) { verifier(ta); }
  });

  var a = document.querySelector("[data-assistant]");
  if (!a) { return; }
  function q(n) { return a.querySelector('[data-a="' + n + '"]'); }
  var base = "/dashboards/" + encodeURIComponent(a.getAttribute("data-tableau"));
  var etiquettes = [];
  q("metrique").addEventListener("change", function () {
    var opt = this.options[this.selectedIndex];
    q("calcul").value = opt && opt.getAttribute("data-compteur") ? "debit" : "valeur";
    remplir(q("par"), [], T("(rien : une seule valeur)"));
    remplir(q("filtre_etiquette"), [], T("(aucun)"));
    remplir(q("filtre_valeur"), [], "—");
    if (!this.value) { return; }
    // En-tête X-Requested-With (401 au lieu de la page de connexion) et
    // échec dit à l'utilisateur : SPEC § 182 (revue de l'interface du 10/12).
    var err = q("erreur");
    if (err) { err.hidden = true; }
    fetch(base + "/labels?metrique=" + encodeURIComponent(this.value), { headers: { "X-Requested-With": "mirador" }, credentials: "same-origin" })
      .then(function (r) {
        if (r.status === 401) { versConnexion(); return null; }
        if (!r.ok) { throw new Error(String(r.status)); }
        return r.json();
      })
      .then(function (d) {
        if (!d) { return; }
        etiquettes = d.etiquettes || [];
        var noms = etiquettes.map(function (e) { return e.nom; });
        remplir(q("par"), noms, T("(rien : une seule valeur)"));
        remplir(q("filtre_etiquette"), noms, T("(aucun)"));
        if (noms.indexOf("instance") >= 0) { q("par").value = "instance"; }
      }).catch(function () {
        if (err) { err.textContent = T("Étiquettes de la métrique illisibles (connexion ?)"); err.hidden = false; }
      });
  });
  q("filtre_etiquette").addEventListener("change", function () {
    var nom = this.value, e = null;
    etiquettes.forEach(function (x) { if (x.nom === nom) { e = x; } });
    remplir(q("filtre_valeur"), e ? e.valeurs : [], "—");
  });
  q("generer").addEventListener("click", function () {
    var d = { metrique: q("metrique").value, calcul: q("calcul").value, combiner: q("combiner").value, par: q("par").value,
      filtre_etiquette: q("filtre_etiquette").value, filtre_valeur: q("filtre_valeur").value };
    if (q("filtres_tableau").checked) { d.filtres_tableau = "1"; }
    var err = q("erreur");
    poster(base + "/build", d).then(function (r) {
      if (r.erreur) { err.textContent = r.erreur; err.hidden = false; return; }
      err.hidden = true;
      var zones = document.querySelectorAll("textarea[data-verifier]"), ta = null;
      zones.forEach(function (z) { if (!ta && !z.value.trim()) { ta = z; } });
      if (!ta) { ta = zones[zones.length - 1]; }
      ta.value = r.expr;
      var leg = ta.form.elements["legende" + ta.getAttribute("data-ligne")];
      if (leg && r.legende) { leg.value = r.legende; }
      var u = ta.form.elements.unite;
      if (u && r.unite !== undefined) { u.value = r.unite || ""; }
      verifier(ta);
      ta.focus();
    }).catch(function () {
      // Avant : rien ne se passait (revue du 25/12).
      err.textContent = T("Requête pas générée (connexion ?) : réessayer, ou recharger la page.");
      err.hidden = false;
    });
  });
})();


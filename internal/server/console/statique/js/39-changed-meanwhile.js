// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/39-changed-meanwhile.js : fiche changée par quelqu'un d'autre pendant la saisie.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Modification à deux (SPEC § 572). Une fiche ouverte dans deux onglets, ou par
// deux personnes : le second enregistrement effaçait le premier sans le dire.
// form[data-garde] : juste avant l'envoi, la page est relue et trois valeurs de
// chaque champ sont comparées :
//  - celle de l'ouverture de la page ;
//  - celle du serveur maintenant ;
//  - celle qui va partir.
// Un champ changé sur le serveur, et que l'envoi remettrait à une autre valeur :
// rien n'est envoyé, la saisie reste, un message montre les champs et laisse
// choisir. Page illisible (session finie, fiche supprimée) : l'envoi part comme
// avant, le serveur répond lui-même. Serveur absent : 38-server-away.js.
(function () {
  if (!window.fetch || !window.DOMParser || !window.WeakMap || !HTMLFormElement.prototype.requestSubmit) { return; }
  var outils = saisieForm, departs = new WeakMap(), enCours = new WeakMap(), MONTRES = 5;
  // Champ comparé : tout ce qui se voit, sauf mots de passe, codes et fichiers
  // (le serveur ne les renvoie jamais).
  function compare(c) {
    return c.name && c.name !== "code" && /^(INPUT|SELECT|TEXTAREA)$/.test(c.tagName) && !/^(hidden|password|file|submit|button|reset|image)$/.test(c.type);
  }
  // Valeur écrite par le serveur dans la page, sans ce qui a été saisi depuis.
  function valeurRecue(c) {
    if (outils.aCocher(c)) { return c.defaultChecked; }
    if (c.tagName !== "SELECT") { return c.defaultValue; }
    var choisis = Array.prototype.filter.call(c.options, function (o) { return o.defaultSelected; }).map(function (o) { return o.value; });
    if (c.multiple) { return choisis; }
    return choisis.length ? choisis[choisis.length - 1] : c.options.length ? c.options[0].value : "";
  }
  // lire : clé (nom, valeur d'une case, rang) → { champ, valeur }.
  function lire(f, valeurDe) {
    var vus = {}, out = {};
    Array.prototype.forEach.call(f.elements, function (c) {
      if (!compare(c)) { return; }
      var k = c.name + (outils.aCocher(c) ? "=" + c.value : "");
      vus[k] = (vus[k] || 0) + 1;
      out[k + "|" + vus[k]] = { c: c, v: valeurDe(c) };
    });
    return out;
  }
  // Champ absent, case décochée, texte vide : la même chose (une machine
  // ajoutée au parc fait une case de plus, sans rien changer à la fiche).
  function egal(a, b) {
    if (Array.isArray(a) && !a.length) { a = ""; }
    if (Array.isArray(b) && !b.length) { b = ""; }
    return JSON.stringify(a || "") === JSON.stringify(b || "");
  }
  function v(etat, k) { return etat[k] ? etat[k].v : undefined; }
  function depart(f) {
    var d = departs.get(f);
    if (!d) { d = { etat: lire(f, valeurRecue), url: location.pathname + location.search }; departs.set(f, d); }
    return d;
  }
  // changes : clés des champs que l'envoi remettrait en arrière.
  function changes(d, maintenant, saisie) {
    var cles = Object.keys(maintenant).concat(Object.keys(d.etat).filter(function (k) { return !maintenant[k]; }));
    return cles.filter(function (k) {
      var champ = (maintenant[k] || saisie[k] || {}).c;
      if (d.partiel && champ && !outils.permis(champ)) { return false; } // valeur de départ pas gardée
      return !egal(v(maintenant, k), v(d.etat, k)) && !egal(v(maintenant, k), v(saisie, k));
    });
  }
  function nomChamp(c) {
    var l = c.labels && c.labels[0], t = c.getAttribute("aria-label") || "";
    if (l && !t) {
      l = l.cloneNode(true);
      l.querySelectorAll("input, select, textarea, small, svg, button, .aide-suite").forEach(function (x) { x.remove(); });
      t = l.textContent;
    }
    return (t || c.name).replace(/\s+/g, " ").trim().replace(/ \([^()]*\)$/, "").slice(0, 80);
  }
  function valeurLisible(x) {
    var c = x && x.c;
    if (!c || !outils.permis(c)) { return ""; }
    if (outils.aCocher(c)) { return x.v ? T("coché") : T("décoché"); }
    var t = c.tagName === "SELECT" ? Array.prototype.filter.call(c.options, function (o) { return [].concat(x.v).indexOf(o.value) >= 0; })
      .map(function (o) { return o.textContent.trim(); }).join(", ") : String(x.v);
    t = t.replace(/\s+/g, " ").trim();
    return t === "" ? T("vide") : "« " + (t.length > 80 ? t.slice(0, 80) + "…" : t) + " »";
  }
  function bouton(texte, classe, geste) {
    var b = document.createElement("button");
    b.type = "button";
    b.className = classe;
    b.textContent = texte;
    b.addEventListener("click", geste);
    return b;
  }
  function retirer(f) {
    var vieux = f.querySelector(".garde-saisie");
    if (vieux) { vieux.remove(); }
  }
  // prevenir : le message, dans le formulaire ; « Prendre ces valeurs » les
  // écrit dans la page (rien n'est envoyé), « Garder les miennes » envoie.
  function prevenir(f, b, cles, maintenant, saisie, url) {
    var boite = document.createElement("div"), p = document.createElement("p"), ul = document.createElement("ul"), gestes = document.createElement("div");
    // Bouton radio : deux clés pour un seul changement, la case cochée suffit.
    var dites = cles.filter(function (k) { var x = maintenant[k]; return !(x && x.c.type === "radio" && !x.v); });
    boite.className = "message attention garde-saisie";
    boite.setAttribute("role", "alert");
    boite.tabIndex = -1;
    p.textContent = T("Rien n'a été enregistré : cette fiche a changé depuis l'ouverture de la page. Votre saisie est toujours là. Valeurs actuelles :");
    dites.slice(0, MONTRES).forEach(function (k) {
      var li = document.createElement("li"), x = maintenant[k], texte = x ? valeurLisible(x) : T("supprimé");
      li.textContent = nomChamp((saisie[k] || x).c) + (texte ? T(" : ") + texte : "");
      ul.appendChild(li);
    });
    if (dites.length > MONTRES) {
      var plus = document.createElement("li");
      plus.textContent = mettre(T("et %d de plus"), dites.length - MONTRES);
      ul.appendChild(plus);
    }
    function accepter() { departs.set(f, { etat: maintenant, url: url }); boite.remove(); }
    // Une ligne de plus ou de moins sur le serveur n'a pas de champ ici.
    var possible = cles.every(function (k) { return saisie[k] && (maintenant[k] || outils.aCocher(saisie[k].c)); });
    gestes.className = "ligne";
    if (possible) {
      gestes.appendChild(bouton(T("Prendre ces valeurs"), "petit", function () {
        accepter();
        cles.forEach(function (k) {
          var c = saisie[k].c;
          outils.poser(c, v(maintenant, k));
          c.dispatchEvent(new Event("input", { bubbles: true }));
          c.dispatchEvent(new Event("change", { bubbles: true }));
        });
        if (b) { b.focus(); }
      }));
    } else {
      gestes.appendChild(bouton(T("Recharger la page"), "petit", function () { location.assign(url); }));
    }
    gestes.appendChild(bouton(T("Enregistrer ma saisie"), "petit secondaire", function () { accepter(); f.requestSubmit(b); }));
    boite.appendChild(p);
    boite.appendChild(ul);
    boite.appendChild(gestes);
    f.appendChild(boite);
    boite.focus({ preventScroll: true });
    boite.scrollIntoView({ block: "center" });
  }
  function relire(f, d) {
    var sig = outils.signature(f), rang = outils.semblables(sig).indexOf(f);
    return fetch(d.url, { headers: { "X-Requested-With": "mirador", "X-Mirador-Fond": "1" }, credentials: "same-origin", cache: "no-store", signal: delaiFetch(5) })
      .then(function (r) { return r.ok && !r.redirected ? r.text() : ""; })
      .then(function (html) {
        var autre = html && outils.semblables(sig, new DOMParser().parseFromString(html, "text/html"))[rang];
        return autre ? lire(autre, valeurRecue) : null;
      });
  }
  // Écouté le premier (capture) : la fiche est relue avant de demander un code.
  document.addEventListener("submit", function (e) {
    var f = e.target, b = e.submitter;
    if (!f.matches || !f.matches("form[data-garde]")) { return; }
    if (enCours.get(f) === "bon") { enCours.delete(f); return; }
    e.preventDefault();
    e.stopImmediatePropagation();
    if (enCours.get(f)) { return; } // second clic
    var d = depart(f);
    enCours.set(f, "lecture");
    retirer(f);
    f.setAttribute("aria-busy", "true");
    relire(f, d).catch(function () { return null; }).then(function (maintenant) {
      // Page pas relue : est-ce le serveur qui ne répond pas (SPEC § 573) ?
      return maintenant || !outils.joignable ? maintenant : outils.joignable().then(function (la) { return la ? null : false; });
    }).then(function (maintenant) {
      f.removeAttribute("aria-busy");
      enCours.delete(f);
      if (maintenant === false) { outils.prevenirAbsent(f, b); return; }
      if (maintenant) {
        var saisie = lire(f, outils.valeur), cles = changes(d, maintenant, saisie);
        if (cles.length) { prevenir(f, b, cles, maintenant, saisie, d.url); return; }
        departs.set(f, { etat: maintenant, url: d.url });
      }
      enCours.set(f, "bon");
      f.requestSubmit(b);
      // Champ refusé par le navigateur : l'envoi n'est pas parti.
      if (enCours.get(f) === "bon") { enCours.delete(f); }
    });
  }, true);
  // Valeurs de départ gardées avec la saisie (37-refused-form.js) : après un
  // refus, la page contient la saisie, pas ce que le serveur a en mémoire.
  outils.base = function (f) {
    if (!f.matches("[data-garde]")) { return null; }
    var d = depart(f), out = {};
    Object.keys(d.etat).forEach(function (k) {
      var x = d.etat[k];
      if (x.c ? outils.permis(x.c) && !/:\/\/[^\s/@]*:[^\s/@]*@/.test(String(x.v)) : true) { out[k] = x.v; }
    });
    return { url: d.url, etat: out };
  };
  var n = outils.note;
  if (n && n.depart && (outils.refusee || document.body.hasAttribute("data-par-envoi"))) {
    var fs = outils.semblables(n.sig), f = fs[n.rang] || fs[0], etat = {};
    if (f && f.matches("[data-garde]")) {
      Object.keys(n.depart.etat).forEach(function (k) { etat[k] = { v: n.depart.etat[k] }; });
      departs.set(f, { etat: etat, url: n.depart.url, partiel: true });
    }
  }
  function noterTous() { document.querySelectorAll("form[data-garde]").forEach(depart); }
  noterTous();
  // Bloc remplacé tout seul (data-vivant) : noté au premier geste dedans.
  ["focusin", "pointerdown"].forEach(function (g) {
    document.addEventListener(g, function (e) {
      var f = e.target.closest && e.target.closest("form[data-garde]");
      if (f) { depart(f); }
    }, true);
  });
})();

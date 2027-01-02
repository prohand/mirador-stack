// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/06-go-to.js : recherche rapide « Aller à… » (Ctrl+K), récents, favoris.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Recherche rapide (Ctrl+K ou bouton « Aller à… », SPEC § 58) : machines,
// conteneurs, sondes, services, tableaux, pages et actions. La liste est lue
// une fois (/data/goto) ; le filtrage se fait ici. Champ vide : favoris
// (☆ pour en ajouter) et pages récentes, retenus par ce navigateur. Tout est
// inséré comme TEXTE. Flèches et Entrée pour choisir.
(function () {
  var boite = null, champ = null, liste = null, tout = null, choix = 0;
  // echec : la dernière lecture de /data/goto a échoué (message affiché ;
  // tout reste null pour relire la liste à l'ouverture suivante).
  var echec = false;
  var cleRecents = "mirador-recents", cleFavoris = "mirador-favoris";
  function lire(cle) {
    try { var v = JSON.parse(window.localStorage.getItem(cle) || "[]"); return Array.isArray(v) ? v : []; } catch (e) { return []; }
  }
  function ecrire(cle, v) { try { window.localStorage.setItem(cle, JSON.stringify(v)); } catch (e) { /* stockage refusé */ } }
  function interne(l) { return typeof l === "string" && l.charAt(0) === "/" && l.charAt(1) !== "/"; }
  // genre : nom affiché du genre d'une ligne (le serveur et ce navigateur
  // gardent le mot français, qui sert aussi aux filtres « Page », « Action »).
  function genre(g) {
    // « Tableau » ici = tableau de bord ; ailleurs, la vue en tableau des
    // machines (« Table ») : une clé à part pour l'anglais.
    var noms = { "Récent": T("Récent"), "Page": T("Page"), "Action": T("Action"), "Machine": T("Machine"),
      "Tableau": (window.MIRADOR_EN && window.MIRADOR_EN["Tableau (type de destination)"]) || "Tableau", "Sonde": T("Sonde"), "Application": T("Application"), "Conteneur": T("Conteneur"),
      "Règle": T("Règle"), "Réglage": T("Réglage") };
    return noms[g] || g;
  }
  // Page récente : notée à chaque ouverture (8 au plus, sans doublon).
  // Clé = chemin et paramètres utiles, sans la période ni le zoom (« periode »,
  // « de », « a ») : une fiche vue en 1 h puis en 7 j reste une seule ligne.
  // Accueil et Conteneurs : sans « vue » (ni « ruche ») non plus, la vue est
  // retenue par le compte (rouvrir un ancien lien la changerait).
  // Les pages « introuvable » (adresse fausse, machine supprimée) ne sont
  // pas notées (SPEC § 182, revue de l'interface du 10/12).
  (function () {
    if (document.querySelector("[data-page-introuvable]")) { return; }
    if (/^\/(login|first-admin|fragments|data)(\/|$)/.test(window.location.pathname)) { return; }
    // sansPeriode : « /machines/web?periode=7d#reseau » → « /machines/web ».
    function sansPeriode(l) {
      var i = l.indexOf("#");
      if (i >= 0) { l = l.slice(0, i); }
      i = l.indexOf("?");
      if (i < 0) { return l; }
      var q = new URLSearchParams(l.slice(i + 1));
      var chemin = l.slice(0, i), enlever = ["periode", "de", "a"];
      if (chemin === "/" || chemin === "/containers") { enlever.push("vue", "ruche"); }
      enlever.forEach(function (k) { q.delete(k); });
      var reste = q.toString();
      return chemin + (reste ? "?" + reste : "");
    }
    var titre = document.title.replace(/ — Mirador$/, ""), lien = sansPeriode(window.location.pathname + window.location.search), vus = {};
    vus[lien] = true;
    // Anciennes lignes (notées avec leur période) ramenées à la même clé :
    // les doublons disparaissent.
    var r = lire(cleRecents).filter(function (x) {
      if (!x || !interne(x.lien)) { return false; }
      x.lien = sansPeriode(x.lien);
      if (vus[x.lien]) { return false; }
      vus[x.lien] = true;
      return true;
    });
    r.unshift({ titre: titre, lien: lien, genre: "Récent" });
    ecrire(cleRecents, r.slice(0, 8));
  })();
  function construire() {
    boite = document.createElement("dialog");
    boite.className = "aller-boite";
    champ = document.createElement("input");
    champ.type = "search";
    champ.placeholder = T("Machine, conteneur, sonde, service, tableau, page…");
    champ.setAttribute("aria-label", T("Aller à"));
    champ.maxLength = 63;
    liste = document.createElement("ul");
    boite.appendChild(champ);
    boite.appendChild(liste);
    document.body.appendChild(boite);
    champ.addEventListener("input", function () { choix = 0; afficher(); });
    champ.addEventListener("keydown", function (e) {
      var liens = liste.querySelectorAll("a.aller-lien"), n = liens.length;
      if (e.key === "ArrowDown" && n) { choix = (choix + 1) % n; marquer(); e.preventDefault(); }
      if (e.key === "ArrowUp" && n) { choix = (choix + n - 1) % n; marquer(); e.preventDefault(); }
      if (e.key === "Enter" && liens[choix]) { window.location = liens[choix].getAttribute("href"); }
    });
    boite.addEventListener("click", function (e) { if (e.target === boite) { boite.close(); } });
  }
  function marquer() {
    var liens = liste.querySelectorAll("a.aller-lien");
    Array.prototype.forEach.call(liens, function (a, i) { a.parentNode.classList.toggle("choisi", i === choix); });
    if (liens[choix]) { liens[choix].scrollIntoView({ block: "nearest" }); }
  }
  function estFavori(lien) { return lire(cleFavoris).some(function (f) { return f.lien === lien; }); }
  function basculerFavori(d) {
    var f = lire(cleFavoris);
    if (estFavori(d.lien)) { f = f.filter(function (x) { return x.lien !== d.lien; }); } else { f.push({ titre: d.titre, lien: d.lien, genre: d.genre }); }
    ecrire(cleFavoris, f.slice(-20));
    afficher();
    champ.focus();
  }
  function section(titre) {
    var li = document.createElement("li");
    li.className = "aller-section";
    li.textContent = titre;
    liste.appendChild(li);
  }
  function ligne(d) {
    var li = document.createElement("li"), a = document.createElement("a"), g = document.createElement("span"), etoile = document.createElement("button");
    a.className = "aller-lien";
    a.setAttribute("href", d.lien);
    a.textContent = d.titre;
    g.textContent = genre(d.genre);
    a.appendChild(g);
    etoile.type = "button";
    etoile.className = "aller-favori";
    var fav = estFavori(d.lien);
    etoile.textContent = fav ? "★" : "☆";
    etoile.title = fav ? T("Retirer des favoris") : T("Ajouter aux favoris");
    etoile.setAttribute("aria-label", etoile.title);
    etoile.addEventListener("click", function (e) { e.preventDefault(); basculerFavori(d); });
    li.appendChild(a);
    li.appendChild(etoile);
    liste.appendChild(li);
  }
  // simple : minuscules et sans accent, « theme » trouve « thème » (SPEC § 611).
  function simple(s) { return s.toLowerCase().normalize("NFD").replace(/[\u0300-\u036f]/g, ""); }
  function afficher() {
    var mots = simple(champ.value).split(/\s+/).filter(Boolean);
    liste.textContent = "";
    if (!mots.length) {
      var fav = lire(cleFavoris).filter(function (x) { return x && interne(x.lien); });
      var rec = lire(cleRecents).filter(function (x) { return x && interne(x.lien) && !estFavori(x.lien); }).slice(0, 5);
      if (fav.length) { section(T("Favoris")); fav.forEach(ligne); }
      if (rec.length) { section(T("Récents")); rec.forEach(ligne); }
      if (tout) { section(T("Pages")); tout.filter(function (d) { return d.genre === "Page"; }).slice(0, 6).forEach(ligne); }
    } else {
      var trouves = (tout || []).filter(function (d) {
        var t = simple(d.titre + " " + d.genre + " " + genre(d.genre));
        return mots.every(function (m) { return t.indexOf(m) >= 0; });
      });
      var actions = trouves.filter(function (d) { return d.genre === "Action"; });
      trouves.filter(function (d) { return d.genre !== "Action"; }).slice(0, 12).forEach(ligne);
      if (actions.length) { section(T("Actions")); actions.slice(0, 4).forEach(ligne); }
    }
    if (!liste.querySelector("a.aller-lien")) {
      var vide = document.createElement("li");
      vide.className = "vide";
      vide.textContent = tout ? T("Rien ne correspond.") : (echec ? T("Recherche indisponible") : T("Chargement…"));
      liste.appendChild(vide);
    }
    marquer();
  }
  function ouvrir() {
    if (!window.HTMLDialogElement) { return; }
    if (!boite) { construire(); }
    if (boite.open) { return; }
    champ.value = "";
    choix = 0;
    echec = false;
    boite.showModal();
    afficher();
    if (tout) { return; }
    fetch("/data/goto", { headers: { "X-Requested-With": "mirador" }, credentials: "same-origin" })
      .then(function (r) {
        if (!r.ok) { throw new Error("goto " + r.status); }
        return r.json();
      })
      .then(function (d) {
        // Liens internes seulement (jamais une adresse complète).
        tout = (d || []).filter(function (x) { return interne(x.lien); });
        afficher();
      })
      // Échec (réseau, session expirée…) : avant, tout = [] et la liste
      // restait vide jusqu'au rechargement de la page. Maintenant tout
      // revient à null : nouvel essai à la prochaine ouverture (revue du 17/12).
      .catch(function () { tout = null; echec = true; afficher(); });
  }
  document.addEventListener("keydown", function (e) {
    if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && (e.key === "k" || e.key === "K")) { e.preventDefault(); ouvrir(); }
  });
  document.addEventListener("click", function (e) {
    if (e.target.closest && e.target.closest("[data-aller]")) { ouvrir(); }
  });
})();


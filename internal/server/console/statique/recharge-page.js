// SPDX-License-Identifier: GPL-3.0-or-later
// recharge-page.js : page entière rechargée en fond, pour l'écran mural
// (/wall) et la page de statut publique (/status/…). SPEC § 182 (revue de
// l'interface du 10/12).
//
// Avant : <meta http-equiv="refresh">. Si le serveur redémarrait, la page
// d'erreur du navigateur restait affichée pour toujours (plus rien pour
// recharger). Maintenant :
//  - la page est redemandée en fond toutes les data-intervalle secondes
//    (sur la balise <script>, défaut 30) ; son contenu n'est remplacé que
//    si la réponse est bonne, sinon nouvel essai un peu plus tard ;
//  - [data-maj-age] dit « mis à jour il y a N s », en orange (classe
//    « vieux ») au-delà de 2 min ;
//  - session expirée (écran mural) : un bandeau le dit, avec le lien vers
//    la page de connexion ; plus de rechargement.
// Textes : attributs data-txt-* de [data-maj-age], traduits par le serveur.
//
// Schéma réseau, onglet Débits (SPEC § 214.7) : deux attributs de plus sur
// la balise <script>, facultatifs :
//  - data-cible : sélecteur CSS de la seule partie remplacée (le menu et le
//    reste de la page ne bougent pas) ; absent : toute la page ;
//  - data-duree-max : secondes après lesquelles le rechargement s'arrête
//    (une page oubliée ne garde pas la session ouverte) ; le texte
//    data-txt-fin de [data-maj-age] le dit.
// Page entière et mise à jour du serveur (SPEC § 625) : si l'adresse de la
// feuille de style ou d'un script a changé, la page est rechargée pour de bon
// (sinon elle garderait l'ancien style des semaines), une fois par quart
// d'heure au plus : jamais de boucle, même si deux versions se répondent.
// Après chaque remplacement, l'événement « mirador:recharge » est envoyé au
// document (le schéma réseau y remet son zoom, SPEC § 214.9).
// Sans JavaScript : <noscript><meta refresh></noscript> dans la page.
"use strict";
(function () {
  var script = document.currentScript;
  var s = parseInt((script && script.getAttribute("data-intervalle")) || "30", 10);
  if (!(s >= 10)) { s = 30; }
  var cible = (script && script.getAttribute("data-cible")) || "";
  var dureeMax = parseInt((script && script.getAttribute("data-duree-max")) || "0", 10) || 0;
  var dernier = Date.now(), prochain = dernier + s * 1000, enCours = false, echec = false, fini = false, expire = false;
  var debut = dernier;
  function texte(el, nom, defaut) { return el.getAttribute("data-txt-" + nom) || defaut; }
  // afficher : âge de la dernière mise à jour réussie.
  function afficher() {
    var el = document.querySelector("[data-maj-age]");
    if (!el) { return; }
    var age = Math.max(0, Math.round((Date.now() - dernier) / 1000));
    var h = Math.floor(age / 3600), m = Math.floor(age / 60) % 60;
    var duree = age < 60 ? age + " s" : h ? h + " h" + (m ? " " + ("0" + m).slice(-2) : "") : m + " min"; // forme commune (SPEC § 286)
    var t = texte(el, "age", "mis à jour il y a %s").replace("%s", duree);
    if (echec) { t += " · " + texte(el, "erreur", "serveur injoignable : nouvel essai bientôt"); }
    if (expire) { t = texte(el, "fin", "rechargement arrêté"); }
    el.textContent = t;
    el.classList.toggle("vieux", age > 120);
  }
  // session : plus de session (écran mural) ; on le dit et on s'arrête.
  function session() {
    fini = true;
    if (document.querySelector("[data-maj-session]")) { return; }
    var el = document.querySelector("[data-maj-age]");
    var p = document.createElement("p");
    p.className = "message erreur maj-session";
    p.setAttribute("role", "alert");
    p.setAttribute("data-maj-session", "");
    var a = document.createElement("a");
    a.href = "/login?suite=" + encodeURIComponent(location.pathname + location.search);
    a.textContent = el ? texte(el, "session", "session expirée : se reconnecter") : "session expirée : se reconnecter";
    p.appendChild(a);
    document.body.insertBefore(p, document.body.firstChild);
  }
  // occupee : menu ouvert, ou liste en cours de choix, dans la partie à
  // remplacer. On attend un peu (une minute au plus) : rien ne doit se fermer.
  var depuisOccupee = 0;
  function occupee() {
    var z = cible && document.querySelector(cible);
    if (!z || !z.querySelector("details.menu-action[open], dialog[open], select:focus")) { depuisOccupee = 0; return false; }
    depuisOccupee = depuisOccupee || Date.now();
    return Date.now() - depuisOccupee < 60000;
  }
  // fichiers : adresses du style et des scripts de l'en-tête d'une page.
  function fichiers(d) {
    return Array.prototype.map.call(d.head.querySelectorAll('link[rel="stylesheet"][href], script[src]'), function (e) {
      return e.getAttribute("href") || e.getAttribute("src");
    }).join(" ");
  }
  // pageNeuve : recharge la page pour de bon si ses fichiers ont changé.
  function pageNeuve(doc) {
    if (fichiers(doc) === fichiers(document)) { return false; }
    try {
      if (Date.now() - Number(sessionStorage.getItem("mirador-page-neuve") || 0) < 900000) { return false; }
      sessionStorage.setItem("mirador-page-neuve", String(Date.now()));
    } catch (e) { return false; } // rien ne retiendrait une boucle
    location.reload();
    return true;
  }
  function recharger() {
    if (enCours || fini || document.hidden) { return; }
    if (dureeMax > 0 && Date.now() - debut > dureeMax * 1000) {
      fini = true;
      expire = true;
      afficher();
      return;
    }
    if (occupee()) { prochain = Date.now() + 2000; return; }
    enCours = true;
    var adresse = location.href;
    fetch(adresse, { headers: { "X-Requested-With": "mirador" }, credentials: "same-origin", cache: "no-store",
      // Serveur gelé : abandon après 20 s, puis nouvel essai (SPEC § 285).
      signal: window.AbortSignal && AbortSignal.timeout ? AbortSignal.timeout(20000) : undefined })
      .then(function (r) {
        // 401 : session expirée (l'en-tête X-Requested-With évite la
        // redirection vers la page de connexion).
        if (r.status === 401 || (r.redirected && /^\/login/.test(new URL(r.url).pathname))) { session(); return null; }
        if (!r.ok) { throw new Error(String(r.status)); }
        return r.text();
      })
      .then(function (html) {
        if (html === null) { return; }
        // Lu par DOMParser (aucun script n'y est exécuté) ; la page vient du
        // serveur (gabarit échappé) et la CSP interdit tout script en ligne.
        var doc = new DOMParser().parseFromString(html, "text/html");
        if (!doc.body || !doc.body.firstElementChild) { throw new Error("page vide"); }
        // Page changée par un clic, ou menu ouvert, pendant la lecture.
        if (cible && (location.href !== adresse || occupee())) { prochain = Date.now() + 2000; return; }
        if (!cible && pageNeuve(doc)) { return; }
        if (cible) {
          var neuf = doc.querySelector(cible), ancien = document.querySelector(cible);
          if (!neuf || !ancien) { throw new Error("partie absente"); }
          ancien.replaceWith(document.importNode(neuf, true));
        } else {
          document.body.replaceChildren.apply(document.body, Array.prototype.slice.call(doc.body.childNodes));
          document.body.className = doc.body.className;
        }
        if (doc.title) { document.title = doc.title; }
        // Les scripts de la page remettent leur état (zoom du schéma réseau).
        document.dispatchEvent(new CustomEvent("mirador:recharge"));
        dernier = Date.now();
        depuisOccupee = 0; // le prochain menu ouvert a de nouveau sa minute
        prochain = dernier + s * 1000;
        echec = false;
      })
      .catch(function () {
        // Serveur coupé ou en redémarrage : la page reste, nouvel essai.
        echec = true;
        prochain = Date.now() + Math.min(s, 15) * 1000;
      })
      .finally(function () { enCours = false; afficher(); });
  }
  // Écran mural (data-flux, SPEC § 524) : rechargé dès qu'une alerte, une
  // sonde ou une machine change ; data-intervalle reste le filet de sécurité.
  if (script && script.hasAttribute("data-flux") && window.EventSource) {
    var flux = null, essais = 0;
    var ouvrir = function () {
      if (flux || fini) { return; }
      flux = new EventSource("/changes");
      flux.addEventListener("ouvert", function () { essais = 0; });
      flux.addEventListener("change", function () { prochain = Math.min(prochain, Date.now()); });
      flux.addEventListener("fin", function () { flux.close(); flux = null; prochain = Date.now(); });
      flux.onerror = function () {
        flux.close();
        flux = null;
        setTimeout(ouvrir, Math.min(120, Math.pow(2, Math.min(++essais, 7))) * 1000);
      };
    };
    ouvrir();
    window.addEventListener("pagehide", function () { if (flux) { flux.close(); flux = null; } });
  }
  setInterval(function () {
    afficher();
    if (Date.now() >= prochain) { recharger(); }
  }, 1000);
  // Retour sur l'onglet (ou écran rallumé) : recharge tout de suite si
  // l'heure est passée.
  document.addEventListener("visibilitychange", function () {
    if (!document.hidden && Date.now() >= prochain) { recharger(); }
  });
  afficher();
})();

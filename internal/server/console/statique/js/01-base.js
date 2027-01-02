// SPDX-License-Identifier: GPL-3.0-or-later
// mirador : petit script sans dépendance (CSP stricte : aucun script en ligne).
//  - data-confirmer="…" sur un bouton : demande confirmation avant d'envoyer ;
//  - data-rafraichir="URL" sur un élément : son contenu HTML est rechargé
//    toutes les data-intervalle secondes (défaut 30), en pause quand
//    l'onglet est caché (aucune requête inutile) ;
//  - data-choix-fournisseur : montre les champs du fournisseur DNS choisi ;
//  - graphiques : voir graphes.js.
"use strict";
// T : texte traduit quand l'interface est en anglais (SPEC § 159) ; le
// français sert de clé (i18n-en.js, chargé avant ce script).
// Champs « Filtrer » qui agissent sans recharger la page (tableaux, parc,
// alertes en cours) : un seul sélecteur pour 07 (touche /) et 33 (adresse).
var CHAMPS_FILTRE = "main input.filtre-tableau, main input[data-filtre-parc], main input[data-filtre-alertes]";
var T = function (s) { var d = window.MIRADOR_EN; return (d && d[s]) || s; };
// mettre : les valeurs à la place des %s / %d d'un texte traduit, dans
// l'ordre : mettre(texte traduit, 3, "web") pour « %d sur %s » → « 3 sur web ».
// (Fonction et pas replace("%s", …) : un « $ » dans une valeur reste tel quel.)
var mettre = function (t) {
  var v = arguments, i = 1;
  return t.replace(/%[sd]/g, function () { return String(v[i++]); });
};
// Durées, écrites comme le serveur (internal/durees, SPEC § 286) ; s en
// secondes. dureeTexte : « 40 s », « 12 min », « 2 h 05 », « 3 j ».
// dureePrecise : « 3 min 05 s », « 4 j 2 h » (comptes à rebours).
// Servent aussi à graphes.js, chargé après.
var dureeTexte = function (s) {
  s = Math.max(0, Math.floor(s));
  if (s < 60) { return s + " s"; }
  if (s < 3600) { return Math.floor(s / 60) + " min"; }
  var m = Math.floor(s % 3600 / 60);
  if (s < 172800) { return Math.floor(s / 3600) + " h" + (m ? " " + ("0" + m).slice(-2) : ""); }
  return Math.floor(s / 86400) + " " + T("j");
};
var dureePrecise = function (s) {
  s = Math.max(0, Math.round(s));
  var reste = s >= 172800 ? Math.floor(s % 86400 / 3600) : s < 3600 && s >= 60 ? s % 60 : 0;
  return dureeTexte(s) + (reste ? s < 3600 ? " " + ("0" + reste).slice(-2) + " s" : " " + reste + " h" : "");
};
// delaiFetch : à donner à fetch (signal) : la demande est abandonnée après s
// secondes. Sans lui, un serveur gelé laissait la demande en attente pour
// toujours, donc sans « Affichage figé » ni nouvel essai (SPEC § 285).
var delaiFetch = function (s) { return window.AbortSignal && AbortSignal.timeout ? AbortSignal.timeout(s * 1000) : undefined; };
// ecrireAdresse : écrit une adresse IP dans e (listes en direct), en lien vers
// sa fiche quand le serveur en donne un (compte administrateur, adresse
// publique : liens_adresses.go).
var ecrireAdresse = function (e, texte, lien) {
  if (!/^\/address\?/.test(lien || "")) { e.appendChild(document.createTextNode(texte)); return; }
  var a = document.createElement("a");
  a.className = "fiche-ip";
  a.href = lien;
  a.textContent = texte;
  e.appendChild(a);
};
// iconeFiche, iconeMachine : l'icône vers la fiche d'une adresse IP ou d'une
// machine, là où le texte sert déjà de filtre (mêmes dessins que {{ficheDe}} et
// {{ficheMachine}} côté serveur).
var iconeLien = function (classe, lien, dessin, titre) {
  var a = document.createElement("a"), svg = "http://www.w3.org/2000/svg", s = document.createElementNS(svg, "svg"), u = document.createElementNS(svg, "use");
  a.className = classe + " fiche-icone";
  a.href = lien;
  a.title = titre;
  a.setAttribute("aria-label", titre);
  s.setAttribute("class", "icone");
  s.setAttribute("aria-hidden", "true");
  u.setAttribute("href", dessin);
  s.appendChild(u);
  a.appendChild(s);
  return a;
};
var iconeFiche = function (ip) {
  return iconeLien("fiche-ip", "/address?ip=" + encodeURIComponent(ip), "#i-cible", mettre(T("Fiche de l'adresse %s"), ip));
};
var iconeMachine = function (nom) {
  return iconeLien("lien-nom", "/machines/" + encodeURIComponent(nom), "#i-machines", mettre(T("Fiche de la machine %s"), nom));
};
// versConnexion : session finie pendant une action : connexion, puis retour ici.
var versConnexion = function () { window.location = "/login?suite=" + encodeURIComponent(window.location.pathname + window.location.search); };
// copieFaite : « Copié ✓ » 1,5 s sur un bouton, puis son texte. Le texte est
// retenu une fois : deux clics rapprochés le perdaient.
var copieFaite = function (b) {
  if (b.texteCopier === undefined) { b.texteCopier = b.textContent; }
  clearTimeout(b.finCopier);
  b.textContent = T("Copié ✓");
  b.finCopier = setTimeout(function () { b.textContent = b.texteCopier; b.texteCopier = undefined; }, 1500);
};
// echapLibre : Échap n'a pas déjà servi à fermer une boîte (code 2FA,
// « Aller à » Ctrl+K, panneau de détail). Au moment de la touche, la boîte
// est encore ouverte : elle se ferme juste après. SPEC § 182 (revue de
// l'interface du 10/12) : Échap quittait aussi « Modifier le menu ».
var echapLibre = function (e) {
  return !e.defaultPrevented && !document.querySelector("dialog[open], .panneau-detail:not([hidden])");
};

// Menus d'action ouverts (Acquitter ▾, Silence ▾, Colonnes, ⋯) : pas de
// rechargement, il les refermerait sous le doigt (SPEC § 182, revue de
// l'interface du 10/12).
var MENUS_OUVERTS = "details.menu-silence[open], details.menu-action[open], details.colonnes[open], details.logs-menu[open]";
// cleDetails : clé stable d'un <details> d'une zone, pour rouvrir après
// rechargement ceux que l'on avait ouverts (ou refermer ceux que l'on
// avait fermés) : id, data-cle, sinon le titre de son résumé (premier
// <strong>, <h2>, <h3> ou <a>, sans les compteurs qui changent). Le rang
// parmi les mêmes clés départage les doublons.
var cleDetails = function (d) {
  if (d.id) { return "#" + d.id; }
  if (d.getAttribute("data-cle")) { return "c:" + d.getAttribute("data-cle"); }
  var s = d.querySelector("summary"), t = "";
  if (s) {
    var titre = s.querySelector("strong, h2, h3, a");
    t = (titre || s).textContent.replace(/\s+/g, " ").trim().slice(0, 80);
  }
  return d.className + "|" + t;
};
var etatDetails = function (zone) {
  var etat = {}, vus = {};
  zone.querySelectorAll("details").forEach(function (d) {
    var c = cleDetails(d);
    vus[c] = (vus[c] || 0) + 1;
    etat[c + "|" + vus[c]] = d.open;
  });
  return etat;
};
var remettreDetails = function (zone, etat) {
  var vus = {};
  zone.querySelectorAll("details").forEach(function (d) {
    var c = cleDetails(d);
    vus[c] = (vus[c] || 0) + 1;
    var v = etat[c + "|" + vus[c]];
    if (v !== undefined && d.open !== v) { d.open = v; }
  });
};
// saisieEnCours : la zone a un champ rempli puis quitté (autre onglet, clic à
// côté), qu'un rechargement viderait (revue du 25/12). Seuls comptent les
// champs touchés par la personne et différents de leur valeur de départ ;
// sans nom (« Filtrer ce tableau »), ils ne sont pas envoyés : ignorés.
var saisieEnCours = (function () {
  function toucher(e) { if (e.target && e.target.name) { e.target.touche = true; } }
  document.addEventListener("input", toucher);
  document.addEventListener("change", toucher);
  function modifie(c) {
    // Cases cochées par une autre (« Tout cocher ») : pas d'événement.
    if (c.matches("[data-masse], [data-cocher]")) { return c.checked; }
    if (!c.touche || c.type === "submit" || c.type === "button") { return false; }
    if (c.type === "checkbox" || c.type === "radio") { return c.checked !== c.defaultChecked; }
    if (c.tagName === "SELECT") {
      var o = Array.prototype.slice.call(c.options), regle = o.some(function (x) { return x.defaultSelected; });
      return o.some(function (x, i) { return x.selected !== (regle || c.multiple ? x.defaultSelected : i === 0); });
    }
    return c.value !== c.defaultValue;
  }
  return function (zone) { return Array.prototype.some.call(zone.querySelectorAll("input, textarea, select"), modifie); };
})();
// pageRetenue : une boîte est ouverte (code 2FA, « Mirador ne répond pas »,
// « Aller à ») ou un formulaire attend de partir (aria-busy). Aucun bloc de la
// page n'est remplacé pendant ce temps : le formulaire qui attend y est
// peut-être, et il serait perdu (SPEC § 625).
var pageRetenue = function () { return !!document.querySelector("dialog[open], form[aria-busy]"); };
// envoyerForm : formulaire envoyé par un script, après une attente, avec son
// bouton b. Plus dans la page (bloc remplacé entre-temps) : le navigateur ne
// l'enverrait pas, sans rien dire ; la page le dit.
var envoyerForm = function (f, b) {
  if (f.isConnected) {
    if (f.requestSubmit) { f.requestSubmit(b); } else { f.submit(); }
    return;
  }
  var zone = document.querySelector("main") || document.body, p = zone.querySelector("[data-envoi-perdu]") || document.createElement("p");
  p.className = "message erreur";
  p.setAttribute("role", "alert");
  p.setAttribute("data-envoi-perdu", "");
  p.textContent = T("Rien n'a été envoyé : la page a changé entre-temps. Recommencer l'action.");
  zone.insertBefore(p, zone.firstChild);
  p.scrollIntoView({ block: "center" });
};
// Un clic ailleurs ou Échap ferme ces menus (SPEC § 274 : « ⋯ » et ★
// restaient ouverts et bloquaient le rechargement de la page). Un menu
// ouvert par le serveur (« Modifier « … » » des logs, data-reste) reste.
var fermerMenus = function (sauf) {
  var fermes = [];
  document.querySelectorAll(MENUS_OUVERTS).forEach(function (d) {
    if (d.hasAttribute("data-reste") || (sauf && d.contains(sauf))) { return; }
    d.open = false;
    fermes.push(d);
  });
  return fermes;
};
document.addEventListener("click", function (e) {
  if (e.target.closest && e.target.closest("dialog")) { return; } // confirmation, code 2FA
  // Lien du menu sous le nom : fermé aussi, la page visée peut être celle-ci (SPEC § 611).
  fermerMenus(e.target.closest && e.target.closest(".menu-compte a") ? null : e.target);
});
document.addEventListener("keydown", function (e) {
  if (e.key !== "Escape" || !echapLibre(e)) { return; }
  var avait = document.activeElement;
  fermerMenus(null).forEach(function (d) {
    var s = d.querySelector("summary");
    if (s && d.contains(avait)) { s.focus(); }
  });
});

document.addEventListener("click", function (e) {
  var b = e.target.closest("[data-confirmer]");
  if (b && !window.confirm(b.getAttribute("data-confirmer"))) {
    e.preventDefault();
  }
});


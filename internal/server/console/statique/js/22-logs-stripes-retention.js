// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/22-logs-stripes-retention.js : logs : une ligne sur deux teintée ; conservation des données.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Logs : une ligne sur deux légèrement teintée (retour du 20/11 : « on ne
// voit pas bien la séparation »). Seules les lignes visibles comptent
// (repli des semblables, filtres, lignes du direct) : recalculé quand le
// tableau change.
(function () {
  var t = document.querySelector("[data-logs-table]");
  if (!t || !t.tBodies[0]) { return; }
  var prevu = false;
  function rayer() {
    prevu = false;
    var n = 0;
    t.querySelectorAll("tr.logs-ligne-log").forEach(function (tr) {
      if (tr.offsetParent === null) { return; } // ligne cachée
      var pair = n++ % 2 === 1;
      if (tr.classList.contains("pair") !== pair) { tr.classList.toggle("pair", pair); }
    });
  }
  function plusTard() {
    if (!prevu) { prevu = true; window.requestAnimationFrame(rayer); }
  }
  new MutationObserver(function (ms) {
    // Nos propres changements de « pair » ne relancent pas le calcul.
    if (ms.every(function (m) { return m.type === "attributes" && m.attributeName === "class" && m.target.tagName === "TR" && m.oldValue !== null &&
      m.oldValue.replace(/\bpair\b/, "").trim() === m.target.className.replace(/\bpair\b/, "").trim(); })) { return; }
    plusTard();
  }).observe(t, { subtree: true, childList: true, attributes: true, attributeFilter: ["class", "hidden"], attributeOldValue: true });
  rayer();
})();

// Conservation des données (retour du 21/11, maquette validée) : la
// prévision de chaque carte et le total du disque se recalculent pendant la
// saisie ; l'avertissement « données supprimées » n'apparaît que si une
// durée ou un plafond baisse (le serveur exige toujours la confirmation et
// le code pour une baisse). Même calcul que conservation_vue.go.
(function () {
  "use strict";
  var f = document.querySelector("[data-cons]");
  document.querySelectorAll("[data-largeur]").forEach(function (i) {
    var p = parseFloat(i.getAttribute("data-largeur")) || 0;
    i.style.width = (p > 0 ? Math.max(p, 0.6) : 0) + "%"; // CSSOM : permis par la CSP
  });
  if (!f) { return; }
  var GO = 1073741824, disque = document.querySelector("[data-cons-disque]");
  // Interface en anglais (SPEC § 159) : point décimal, « GB », « 30 d ».
  var EN = document.documentElement.lang === "en";
  function virgule(s) { return EN ? s : s.replace(".", ","); }
  function taille(n) {
    if (n >= GO) { return virgule((n / GO).toFixed(1)) + (EN ? " GB" : " Go"); }
    if (n >= 1048576) { return virgule((n / 1048576).toFixed(1)) + (EN ? " MB" : " Mo"); }
    if (n >= 1024) { return Math.round(n / 1024) + (EN ? " kB" : " Ko"); }
    return n <= 0 ? "0" : Math.round(n) + (EN ? " bytes" : " octets");
  }
  function texteSec(sel, sec) {
    for (var i = 0; i < sel.options.length; i++) {
      if (parseInt(sel.options[i].getAttribute("data-sec"), 10) === sec) { return sel.options[i].textContent.replace(/ \([^)]*\)$/, ""); } // sans « (réglage actuel) »
    }
    return Math.round(sec / 86400) + (EN ? " d" : " j");
  }
  function secChoisie(sel) { return parseInt(sel.options[sel.selectedIndex].getAttribute("data-sec"), 10) || 0; }
  function nombre(attr, el) { return parseFloat(el.getAttribute(attr)) || 0; }
  function calculer() {
    var total = disque ? nombre("data-base", disque) : 0, baisses = [], mails = [];
    f.querySelectorAll("[data-cons-carte]").forEach(function (k) {
      var titre = k.querySelector("h3").textContent;
      if (k.getAttribute("data-cons-carte") === "historique") {
        k.querySelectorAll("select[data-cons-duree]").forEach(function (sel) {
          var cle = sel.getAttribute("data-cons-duree"), avant = nombre("data-actuel-" + cle, k), sec = secChoisie(sel);
          if (sec < avant) {
            baisses.push(mettre(T("%s : %s → %s (plus ancien que %s supprimé)"), cle === "audit" ? T("Journal d'audit") : T("Alertes résolues et envois"),
              texteSec(sel, avant), texteSec(sel, sec), texteSec(sel, sec)));
          }
        });
        return;
      }
      if (k.getAttribute("data-cons-carte") === "mail") { // messages : en jours, sans plafond
        var c = k.querySelector("[data-cons-duree]"), j = nombre("data-actuel-jours", k);
        if (parseInt(c.value, 10) < j) {
          var choisi = c.options[c.selectedIndex].textContent, actuel = c.querySelector('option[value="' + j + '"]');
          mails.push(mettre(T("%s : %s → %s (plus ancien que %s supprimé)"), k.querySelector("small").textContent, actuel ? actuel.textContent : j, choisi, choisi));
        }
        return;
      }
      var sel = k.querySelector("[data-cons-duree]"), champ = k.querySelector("[data-cons-plafond]"), prev = k.querySelector("[data-cons-prev]");
      var pj = nombre("data-par-jour", k), occupe = nombre("data-occupe", k), avantSec = nombre("data-actuel-sec", k), avantPl = nombre("data-actuel-plafond", k);
      var sec = secChoisie(sel), go = parseFloat((champ.value || "0").replace(",", ".")), pl = isNaN(go) || go < 0 ? 0 : Math.round(go * GO);
      var jours = sec / 86400, brut = pj * jours, prevu = brut, texte;
      if (pj <= 0) {
        prevu = occupe;
        texte = T("Prévu : pas encore mesuré (moins d'une heure de données)");
      } else if (pl > 0 && brut > pl) {
        prevu = pl;
        texte = mettre(T("Prévu : %s (%s × %s = %s, limité par le plafond : ~%d j gardés)"), taille(pl), texteSec(sel, sec), taille(pj), taille(brut), Math.floor(pl / pj));
      } else {
        texte = mettre(T("Prévu : %s (%s × %s)"), taille(brut), texteSec(sel, sec), taille(pj));
      }
      prev.textContent = texte;
      prev.classList.toggle("limite", pj > 0 && pl > 0 && brut > pl);
      total += Math.max(prevu, occupe);
      if (sec < avantSec) {
        baisses.push(mettre(T("%s : %s → %s (plus ancien que %s supprimé)"), titre, texteSec(sel, avantSec), texteSec(sel, sec), texteSec(sel, sec)));
      }
      if (pl > 0 && (avantPl === 0 || pl < avantPl)) {
        baisses.push(mettre(T("Plafond %s : %s → %s (le plus ancien au-delà supprimé)"), titre.toLowerCase(), avantPl ? taille(avantPl) : T("aucun"), taille(pl)));
      }
    });
    if (disque) {
      var t = disque.querySelector("[data-cons-prevu-total]"), etat = disque.querySelector("[data-cons-etat]");
      if (t) { t.textContent = taille(total); }
      var reste = nombre("data-libre", disque) - (total - nombre("data-mirador", disque)), tot = nombre("data-total", disque);
      if (etat && tot > 0) {
        var c = reste < 0 ? ["erreur", T("Pas assez de place")] : reste < Math.max(2 * GO, tot / 20) ? ["attention", T("Peu de place")] : ["ok", T("Assez de place")];
        etat.className = "pastille " + c[0];
        etat.textContent = c[1];
      }
    }
    var bloc = f.querySelector("[data-cons-baisse]"), txt = f.querySelector("[data-cons-baisse-texte]");
    bloc.hidden = !baisses.length && !mails.length;
    if (bloc.hidden) { f.querySelector("[data-cons-confirmer]").checked = false; }
    lister(txt, T("Ces données seront supprimées 5 min après l'enregistrement (annulable d'ici là) :"), baisses);
    lister(f.querySelector("[data-cons-baisse-mails]"), T("Ces messages seront supprimés dans l'heure, sans annulation possible :"), mails);
  }
  // Une phrase et sa liste ; rien si la liste est vide.
  function lister(zone, titre, l) {
    zone.textContent = "";
    zone.hidden = !l.length;
    if (!l.length) { return; }
    var p = document.createElement("span"), ul = document.createElement("ul");
    p.textContent = titre;
    l.forEach(function (b) { var li = document.createElement("li"); li.textContent = b; ul.appendChild(li); });
    zone.appendChild(p);
    zone.appendChild(ul);
  }
  f.addEventListener("input", calculer);
  f.addEventListener("change", calculer);
  calculer();
})();


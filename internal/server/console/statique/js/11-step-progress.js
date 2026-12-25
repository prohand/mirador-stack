// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/11-step-progress.js : rechargement pendant une étape qui avance (data-recharger).
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Rechargement automatique (SPEC § 32) : [data-recharger="15"] tant qu'une
// étape avance (création d'un certificat, mise à jour du serveur), sauf si
// on est en train de remplir un champ.
// Retour du 21/11 : pendant la mise à jour du serveur, un rechargement
// complet tombait parfois pendant le redémarrage du conteneur et le
// navigateur restait sur sa page « serveur inaccessible ». Désormais la
// page est demandée en fond : si le serveur ne répond pas, on garde la page
// affichée avec un message et on réessaie ; s'il répond, seul le bloc qui
// avance est remplacé (rechargement complet seulement quand il a fini).
(function () {
  var el = document.querySelector("[data-recharger]");
  if (!el) { return; }
  var s = Math.max(5, parseInt(el.getAttribute("data-recharger"), 10) || 15);
  var coupeDepuis = 0; // heure de la première absence de réponse
  var note = null;
  function noter(texte) {
    if (!texte) { if (note) { note.remove(); note = null; } return; }
    if (!note) {
      note = document.createElement("p");
      note.className = "message attention";
      note.setAttribute("role", "status");
      el.parentNode.insertBefore(note, el);
    }
    note.textContent = texte;
  }
  // Saisie en cours (revue du 25/12) : un champ rempli puis quitté (autre
  // onglet, clic à côté) était vidé par le rechargement. Seuls comptent les
  // champs touchés par la personne et différents de leur valeur de départ ;
  // sans nom (« Filtrer ce tableau »), ils ne sont pas envoyés : ignorés.
  document.addEventListener("input", toucher);
  document.addEventListener("change", toucher);
  function toucher(e) { if (e.target && e.target.name) { e.target.touche = true; } }
  function modifie(c) {
    if (!c.touche || c.type === "submit" || c.type === "button") { return false; }
    if (c.type === "checkbox" || c.type === "radio") { return c.checked !== c.defaultChecked; }
    if (c.tagName === "SELECT") {
      var o = Array.prototype.slice.call(c.options), regle = o.some(function (x) { return x.defaultSelected; });
      return o.some(function (x, i) { return x.selected !== (regle || c.multiple ? x.defaultSelected : i === 0); });
    }
    return c.value !== c.defaultValue;
  }
  function saisie(zone) { return Array.prototype.some.call(zone.querySelectorAll("input, textarea, select"), modifie); }
  function suivant() { setTimeout(essayer, s * 1000); }
  function absent() {
    if (!coupeDepuis) { coupeDepuis = Date.now(); }
    var sec = Math.round((Date.now() - coupeDepuis) / 1000);
    noter(mettre(T("Le serveur ne répond pas pour l'instant (redémarrage en cours ?) : nouvel essai toutes les %d s, la page se mettra à jour toute seule."), s) +
      (sec > 0 ? " " + mettre(T("Sans réponse depuis %d s."), sec) : ""));
    suivant();
  }
  function essayer() {
    var a = document.activeElement;
    if (document.hidden || (a && /^(INPUT|TEXTAREA|SELECT)$/.test(a.tagName)) || el.querySelector(MENUS_OUVERTS) || saisie(el)) { suivant(); return; }
    var ctl = window.AbortController ? new AbortController() : null;
    var minuterie = ctl ? setTimeout(function () { ctl.abort(); }, 8000) : 0;
    fetch(window.location.href, { cache: "no-store", credentials: "same-origin", signal: ctl ? ctl.signal : undefined })
      .then(function (r) {
        clearTimeout(minuterie);
        if (!r.ok) { absent(); return null; } // 502/503/504 du proxy pendant le redémarrage
        if (r.redirected) { window.location.href = r.url; return null; } // session perdue : connexion
        return r.text();
      })
      .then(function (html) {
        if (html === null || html === undefined) { return; }
        var doc = new DOMParser().parseFromString(html, "text/html");
        var neuf = doc.querySelector("[data-recharger]");
        if (!neuf) { // terminé : page complète (serveur joignable)
          if (!saisie(document)) { window.location.reload(); return; }
          coupeDepuis = 0;
          noter(T("C'est terminé. La page n'est pas rechargée, pour garder votre saisie : l'enregistrer, ou recharger la page pour voir le résultat."));
          suivant();
          return;
        }
        coupeDepuis = 0;
        noter("");
        var copie = document.importNode(neuf, true);
        remettreDetails(copie, etatDetails(el)); // blocs repliés ou ouverts : gardés
        el.replaceWith(copie);
        el = copie;
        // Bloc neuf : tableaux en cartes sur téléphone, tri… (retour du
        // 21/11 : la liste des sondes redevenait un tableau trop large).
        document.dispatchEvent(new Event("mirador:fragment"));
        suivant();
      })
      .catch(function () { clearTimeout(minuterie); absent(); });
  }
  suivant();
})();


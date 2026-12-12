// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/09-theme-aides.js : thème, champs du fournisseur DNS du certificat, aides affichées ou masquées.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/LISEZMOI.md). Mode strict donné par 01-base.js.

// --- Thème par utilisateur (SPEC § 25) ------------------------------------------
// Sélecteur Jour / Nuit / Auto en bas du menu : le thème change tout de
// suite, puis le choix est enregistré dans le compte (sans recharger).
// Menu replié : seul le choix actif est montré, un clic passe au suivant.
(function () {
  "use strict";
  var form = document.querySelector("[data-themes]");
  if (!form) { return; }
  var ordre = ["clair", "sombre", "auto"];
  var boutons = form.querySelectorAll("button[name=theme]");
  function appliquer(theme) {
    if (theme === "auto") { document.documentElement.removeAttribute("data-theme"); }
    else { document.documentElement.setAttribute("data-theme", theme); }
    boutons.forEach(function (b) { b.setAttribute("aria-checked", b.value === theme ? "true" : "false"); });
    document.dispatchEvent(new CustomEvent("mirador:theme", { detail: theme }));
  }
  form.addEventListener("click", function (e) {
    var b = e.target.closest("button[name=theme]");
    if (!b) { return; }
    e.preventDefault();
    var theme = b.value;
    var appli = document.getElementById("appli");
    if (appli && appli.classList.contains("replie") && b.getAttribute("aria-checked") === "true") {
      theme = ordre[(ordre.indexOf(theme) + 1) % ordre.length];
    }
    appliquer(theme);
    fetch(form.getAttribute("action"), { method: "POST", credentials: "same-origin",
      headers: { "X-Requested-With": "mirador", "X-CSRF": document.body.getAttribute("data-csrf") || "" },
      body: new URLSearchParams({ theme: theme }) }).catch(function () { /* gardé pour cette page */ });
  });
})();

// Réglages du certificat : seuls les champs du fournisseur DNS choisi sont
// montrés et envoyés (les autres sont désactivés).
document.addEventListener("change", function (e) {
  var choix = e.target.closest("[data-choix-fournisseur]");
  if (!choix) { return; }
  choix.form.querySelectorAll("[data-fournisseur]").forEach(function (f) {
    var actif = f.getAttribute("data-fournisseur") === choix.value;
    f.hidden = !actif;
    f.disabled = !actif;
  });
});

// --- Aides affichées / masquées (SPEC § 26) ---------------------------------------
// Bouton « Avec aides / Sans aides » en bas du menu : la page change tout de
// suite, puis le choix est enregistré dans le compte (sans recharger).
// Menu replié : seul le choix actif est montré, un clic passe à l'autre.
(function () {
  "use strict";
  var form = document.querySelector("[data-aides]");
  if (!form) { return; }
  var boutons = form.querySelectorAll("button[name=aides]");
  form.addEventListener("click", function (e) {
    var b = e.target.closest("button[name=aides]");
    if (!b) { return; }
    e.preventDefault();
    var choix = b.value;
    var appli = document.getElementById("appli");
    if (appli && appli.classList.contains("replie") && b.getAttribute("aria-checked") === "true") {
      choix = choix === "avec" ? "sans" : "avec";
    }
    document.body.classList.toggle("sans-aides", choix === "sans");
    boutons.forEach(function (x) { x.setAttribute("aria-checked", x.value === choix ? "true" : "false"); });
    fetch(form.getAttribute("action"), { method: "POST", credentials: "same-origin",
      headers: { "X-Requested-With": "mirador", "X-CSRF": document.body.getAttribute("data-csrf") || "" },
      body: new URLSearchParams({ aides: choix }) }).catch(function () { /* gardé pour cette page */ });
  });
})();


// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/13-protected-actions.js : actions protégées (code 2FA), mode administration.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Actions protégées (boutons data-code) : si le mode administration est
// fermé, le code 2FA est demandé dans une petite boîte au moment d'envoyer,
// sans perdre ce qui est saisi dans le formulaire. Le serveur vérifie tout ;
// sans JavaScript, il répond « code 2FA demandé » et le mode administration
// s'ouvre depuis « Mon compte ».
//  - data-code : toujours ;
//  - data-code-sauf="nom" : pas si la case de ce nom est cochée (essai) ;
//  - data-code-long="nom" : seulement si la fin (début + durée du champ, ou
//    champ « fin ») est à plus de 24 h d'ici ;
//  - data-code-cases : seulement si une case data-code-case a changé
//    (« allumer » : cochée ; « toujours » : cochée ou décochée, et code neuf
//    même en mode administration) ;
//  - data-code-si="nom=valeur" : seulement si ce champ a cette valeur.
(function () {
  if (!window.HTMLDialogElement) { return; }
  var boite = null, champ = null, suite = null;
  // Durées du serveur : « 90m », « 2h », « 1d12h », « 1w »… en secondes
  // (NaN si le texte n'est pas une durée : le serveur tranchera).
  function secondes(texte) {
    var unites = { ms: 0.001, s: 1, m: 60, h: 3600, d: 86400, w: 604800, y: 31536000 };
    var re = /(\d+)(ms|s|m|h|d|w|y)/g, total = 0, lu = 0, m;
    texte = String(texte).trim();
    while ((m = re.exec(texte))) { total += parseInt(m[1], 10) * unites[m[2]]; lu += m[0].length; }
    return lu === texte.length && lu > 0 ? total : NaN;
  }
  function demander(apres) {
    if (!boite) {
      boite = document.createElement("dialog");
      boite.className = "code-boite";
      var f = document.createElement("form");
      f.method = "dialog";
      var titre = document.createElement("h2");
      titre.textContent = T("Action protégée");
      var texte = document.createElement("p");
      texte.textContent = T("Saisir le code 2FA. Il ouvre aussi le mode administration : plus de code pendant quelques minutes.");
      // Champ « nom d'utilisateur » sans nom : pour que le gestionnaire de
      // mots de passe propose le bon code (jamais envoyé au serveur).
      // Mêmes repères que la page de connexion (Bitwarden / Vaultwarden
      // cherchent « username » puis un champ « totp » / « one-time-code ») :
      // sans nom ni id, Bitwarden ne proposait pas le code ici (19/11).
      // Formulaire « dialog » : rien n'est envoyé au serveur par ce biais.
      var u = document.createElement("input");
      u.type = "text"; u.name = "username"; u.autocomplete = "username"; u.readOnly = true; u.hidden = true; u.tabIndex = -1;
      u.value = document.body.getAttribute("data-utilisateur") || "";
      var label = document.createElement("label");
      label.className = "code toujours";
      label.textContent = T("Code 2FA") + " ";
      champ = document.createElement("input");
      champ.id = "totp-boite"; champ.name = "totp";
      champ.setAttribute("aria-label", T("Code 2FA à usage unique (TOTP)"));
      champ.type = "text"; champ.inputMode = "numeric"; champ.autocomplete = "one-time-code";
      champ.pattern = "[0-9 ]{6,7}"; champ.maxLength = 7; champ.required = true; champ.placeholder = "123456";
      label.appendChild(champ);
      var boutons = document.createElement("div");
      boutons.className = "ligne";
      var non = document.createElement("button");
      non.type = "button"; non.className = "secondaire"; non.textContent = T("Annuler");
      non.addEventListener("click", function () { suite = null; boite.close(); });
      var oui = document.createElement("button");
      oui.textContent = T("Valider");
      boutons.appendChild(non); boutons.appendChild(oui);
      f.appendChild(titre); f.appendChild(texte); f.appendChild(u); f.appendChild(label); f.appendChild(boutons);
      f.addEventListener("submit", function () {
        var s = suite, code = champ.value;
        suite = null;
        if (s) { window.setTimeout(function () { s(code); }, 0); }
      });
      boite.appendChild(f);
      document.body.appendChild(boite);
    }
    suite = apres;
    champ.value = "";
    boite.showModal();
    champ.focus();
  }
  // Mode administration (retour du 21/11) : ouvert seulement jusqu'à sa fin,
  // même sur une page restée ouverte longtemps (PWA). À la fin, le bandeau
  // vert laisse place au bandeau « fermé » avec son bouton « Ouvrir », et
  // le code 2FA est de nouveau demandé avant d'envoyer un formulaire.
  var resteAdmin = parseInt(document.body.getAttribute("data-mode-admin-reste") || "0", 10);
  var finAdmin = resteAdmin > 0 ? Date.now() + resteAdmin * 1000 : 0;
  function modeAdminOuvert() { return finAdmin > 0 && Date.now() < finAdmin; }
  function fermerModeAdmin() {
    finAdmin = 0;
    document.body.removeAttribute("data-mode-admin");
    var vert = document.querySelector("[data-bandeau-admin]"), ferme = document.querySelector("[data-bandeau-admin-ferme]");
    if (vert) { vert.hidden = true; }
    if (ferme) { ferme.hidden = false; }
  }
  if (finAdmin) {
    // Minuterie, et contrôle au retour sur l'appli (minuteries gelées en
    // arrière-plan sur téléphone).
    window.setTimeout(fermerModeAdmin, resteAdmin * 1000);
    document.addEventListener("visibilitychange", function () {
      if (!document.hidden && finAdmin && !modeAdminOuvert()) { fermerModeAdmin(); }
    });
  }
  function caseChangee(form, quand) {
    return Array.prototype.some.call(form.querySelectorAll('[data-code-case="' + quand + '"]'), function (c) {
      return c.checked !== c.defaultChecked && (c.checked || quand === "toujours");
    });
  }
  document.addEventListener("submit", function (e) {
    var b = e.submitter, form = e.target;
    if (!b || !form || !form.querySelector) { return; }
    var cases = b.hasAttribute("data-code-cases"), neuf = cases && caseChangee(form, "toujours");
    if (modeAdminOuvert() && !neuf) { return; }
    var besoin = b.hasAttribute("data-code") || neuf || (cases && caseChangee(form, "allumer"));
    var si = (b.getAttribute("data-code-si") || "").split("=");
    if (si.length === 2 && form.elements[si[0]] && form.elements[si[0]].value === si[1]) { besoin = true; }
    if (besoin && b.getAttribute("data-code-sauf")) {
      var c = form.querySelector('input[type="checkbox"][name="' + b.getAttribute("data-code-sauf") + '"]');
      besoin = !(c && c.checked);
    }
    if (!besoin && b.getAttribute("data-code-long")) {
      var d = form.elements[b.getAttribute("data-code-long")];
      // Fin à plus de 24 h d'ici, silence posé pour plus tard compris (SPEC § 315).
      var fin = form.elements.fin, deb = form.elements.debut;
      var avance = deb && deb.value ? Math.max(0, (Date.parse(deb.value) - Date.now()) / 1000) : 0;
      besoin = !!d && avance + secondes(d.value) > 86400;
      // « Jusqu'à » rempli (SPEC § 215) : il remplace la durée.
      if (fin && fin.value) { besoin = Date.parse(fin.value) - Date.now() > 86400000; }
    }
    if (!besoin) { return; }
    var saisi = form.querySelector('input[name="code"]');
    if (saisi && saisi.value.trim() !== "") { return; } // code déjà là : on envoie
    e.preventDefault();
    demander(function (code) {
      if (!saisi) {
        saisi = document.createElement("input");
        saisi.type = "hidden"; saisi.name = "code";
        form.appendChild(saisi);
      }
      saisi.value = code;
      // Même bouton (son nom et sa valeur partent avec le formulaire).
      if (form.requestSubmit) { form.requestSubmit(b); } else { form.submit(); }
    });
  });
})();


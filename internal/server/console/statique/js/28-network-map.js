// SPDX-License-Identifier: GPL-3.0-or-later
// ===== js/28-network-map.js : schéma réseau, zoom, plein écran, image PNG.
// Partie de mirador.js : collée à la suite des autres au démarrage du
// serveur (voir js/README.md). Mode strict donné par 01-base.js.

// Schéma réseau, lot 4 (maquette validée le 13/12, SPEC § 214.9) :
//  - zoom : boutons − / + / Ajuster, Ctrl + molette (autour du pointeur),
//    glisser pour déplacer le dessin agrandi ;
//  - plein écran (API Fullscreen, sinon le cadre couvre la fenêtre) ;
//    Échap pour sortir ; le volet s'ouvre par-dessus, à droite ;
//  - un clic sur un élément du dessin ou du volet (même vue) recharge
//    seulement la partie #sr-direct : le zoom et le plein écran restent ;
//  - image PNG : le SVG exporté par le serveur est dessiné dans un canevas
//    par le navigateur (aucun calcul d'image sur le serveur).
// Sans JavaScript : la page marche comme avant (liens), exports compris
// (sauf le PNG, caché). Aucun style en ligne : la largeur du dessin est
// posée par l'objet style (CSSOM), permis par la CSP.
(function () {
  var ecran = document.querySelector("[data-sr-ecran]");
  if (!ecran) { return; }
  var zoom = 1; // 1 : dessin à la largeur de la carte (640 px au moins)
  var LARGEUR_MIN = 640; // comme .sr-svg dans mirador.css
  var ajuste = true; // tout le dessin est montré tant que le zoom n'est pas touché
  var MIN = 0.25, MAX = 4;
  var defilX = 0, defilY = 0; // dernier défilement du dessin (gardé au rechargement)

  function defile() { return ecran.querySelector("[data-sr-defile]"); }
  function dessin() { var d = defile(); return d ? d.querySelector("svg.sr-svg") : null; }
  function estPlein() { return ecran.classList.contains("sr-plein"); }

  // montrer : commandes qui demandent JavaScript, texte du bouton plein écran.
  function montrer() {
    ecran.querySelectorAll("[data-sr-zoom], [data-sr-plein], [data-sr-png]").forEach(function (el) { el.hidden = false; });
    var b = ecran.querySelector("[data-sr-plein]");
    if (b) {
      b.textContent = b.getAttribute(estPlein() ? "data-txt-quitter" : "data-txt-entrer");
      b.setAttribute("aria-pressed", estPlein() ? "true" : "false");
    }
  }

  // largeur100 : largeur du dessin à 100 % ; plus large que la carte sur un
  // téléphone (SPEC § 570).
  function largeur100(d) { return Math.max(d.clientWidth, LARGEUR_MIN); }

  // appliquer : largeur du dessin selon le zoom.
  function appliquer() {
    var d = defile(), s = dessin();
    if (!d || !s) { return; }
    if (Math.abs(zoom - 1) < 0.001) {
      zoom = 1;
      s.style.width = "";
      s.style.minWidth = "";
      d.classList.remove("sr-zoome");
    } else {
      d.classList.add("sr-zoome");
      s.style.minWidth = "0";
      s.style.width = Math.floor(largeur100(d) * zoom) + "px";
    }
    var p = ecran.querySelector("[data-sr-pct]");
    if (p) { p.textContent = Math.round(zoom * 100) + " %"; }
  }

  // zoomer : nouveau zoom, le point (cx, cy) de l'écran reste sous le
  // pointeur (centre de la carte par défaut).
  function zoomer(z, cx, cy) {
    var d = defile(), s = dessin();
    if (!d || !s) { return; }
    z = Math.min(MAX, Math.max(MIN, z));
    ajuste = false;
    var r = d.getBoundingClientRect();
    if (cx === undefined) { cx = r.left + d.clientWidth / 2; cy = r.top + Math.min(d.clientHeight, window.innerHeight) / 2; }
    var avant = s.getBoundingClientRect();
    var fx = (cx - avant.left) / (avant.width || 1), fy = (cy - avant.top) / (avant.height || 1);
    zoom = z;
    appliquer();
    var apres = s.getBoundingClientRect();
    d.scrollLeft += apres.left + fx * apres.width - cx;
    d.scrollTop += apres.top + fy * apres.height - cy;
  }

  // ajuster : tout le dessin visible (en plein écran : largeur et hauteur ;
  // sinon : la largeur de la carte, même sur un téléphone).
  function ajuster() {
    var d = defile(), s = dessin();
    if (!d || !s || !d.clientWidth) { return; }
    ajuste = true;
    var large = d.clientWidth;
    if (estPlein() && s.viewBox && s.viewBox.baseVal && s.viewBox.baseVal.width > 0) {
      var vb = s.viewBox.baseVal;
      large = Math.min(large, d.clientHeight * vb.width / vb.height);
    }
    zoom = Math.max(MIN, Math.min(1, large / largeur100(d)));
    appliquer();
    d.scrollLeft = 0;
    d.scrollTop = 0;
  }

  // --- Plein écran ---------------------------------------------------------
  function entrer() { ecran.classList.add("sr-plein"); montrer(); appliquer(); }
  function sortir() { ecran.classList.remove("sr-plein"); montrer(); if (ajuste) { ajuster(); } else { appliquer(); } }
  function basculer() {
    if (estPlein()) {
      if (document.fullscreenElement) { document.exitFullscreen().catch(sortir); } else { sortir(); }
      return;
    }
    // Sans l'API (iPhone) ou refusée : le cadre couvre la fenêtre.
    if (ecran.requestFullscreen) { ecran.requestFullscreen().catch(entrer); } else { entrer(); }
  }
  document.addEventListener("fullscreenchange", function () {
    if (document.fullscreenElement === ecran) { entrer(); } else if (estPlein()) { sortir(); }
  });
  document.addEventListener("keydown", function (ev) {
    if (ev.key === "Escape" && estPlein() && !document.fullscreenElement) { sortir(); }
  });

  // --- Boutons ---------------------------------------------------------------
  ecran.addEventListener("click", function (ev) {
    var b = ev.target.closest("[data-sr-moins], [data-sr-plus], [data-sr-ajuster], [data-sr-plein]");
    if (!b) { return; }
    if (b.hasAttribute("data-sr-moins")) { zoomer(zoom / 1.25); }
    if (b.hasAttribute("data-sr-plus")) { zoomer(zoom * 1.25); }
    if (b.hasAttribute("data-sr-ajuster")) { ajuster(); }
    if (b.hasAttribute("data-sr-plein")) { basculer(); }
  });

  // Ctrl + molette (et le pincement des pavés tactiles, vu comme tel).
  ecran.addEventListener("wheel", function (ev) {
    if (!(ev.ctrlKey || ev.metaKey) || !ev.target.closest("[data-sr-defile]")) { return; }
    ev.preventDefault();
    zoomer(zoom * Math.pow(1.0015, -ev.deltaY), ev.clientX, ev.clientY);
  }, { passive: false });

  // Défilement gardé : le rechargement (onglet Débits, clic) le remet.
  ecran.addEventListener("scroll", function (ev) {
    if (ev.target.hasAttribute && ev.target.hasAttribute("data-sr-defile")) {
      defilX = ev.target.scrollLeft;
      defilY = ev.target.scrollTop;
    }
  }, true);

  // --- Glisser pour déplacer (souris, stylet ; le doigt défile déjà) -----------
  var glisse = null, annulerClic = false;
  ecran.addEventListener("pointerdown", function (ev) {
    var d = ev.target.closest("[data-sr-defile]");
    if (!d || ev.button !== 0 || ev.pointerType === "touch" || !d.classList.contains("sr-zoome")) { return; }
    glisse = { d: d, x: ev.clientX, y: ev.clientY, sl: d.scrollLeft, st: d.scrollTop, bouge: false };
  });
  ecran.addEventListener("pointermove", function (ev) {
    if (!glisse) { return; }
    var dx = ev.clientX - glisse.x, dy = ev.clientY - glisse.y;
    if (!glisse.bouge && Math.abs(dx) + Math.abs(dy) < 5) { return; }
    if (!glisse.bouge) {
      glisse.bouge = true;
      glisse.d.classList.add("sr-glisse");
      try { glisse.d.setPointerCapture(ev.pointerId); } catch (e) { /* pointeur déjà relâché */ }
    }
    glisse.d.scrollLeft = glisse.sl - dx;
    glisse.d.scrollTop = glisse.st - dy;
  });
  function finGlisse() {
    if (!glisse) { return; }
    if (glisse.bouge) { annulerClic = true; setTimeout(function () { annulerClic = false; }, 0); }
    glisse.d.classList.remove("sr-glisse");
    glisse = null;
  }
  ecran.addEventListener("pointerup", finGlisse);
  ecran.addEventListener("pointercancel", finGlisse);
  // Un glisser n'ouvre pas l'élément sous le pointeur ; pas de glisser-déposer des liens.
  ecran.addEventListener("click", function (ev) {
    if (annulerClic) { ev.preventDefault(); ev.stopPropagation(); annulerClic = false; }
  }, true);
  ecran.addEventListener("dragstart", function (ev) {
    if (ev.target.closest && ev.target.closest("[data-sr-defile]")) { ev.preventDefault(); }
  });

  // --- Clic sur un élément : seulement #sr-direct rechargé ----------------------
  function apresRecharge() {
    montrer();
    appliquer();
    var d = defile();
    if (d) { d.scrollLeft = defilX; d.scrollTop = defilY; }
  }
  document.addEventListener("mirador:recharge", apresRecharge);

  function charger(href, pousser) {
    return fetch(href, { headers: { "X-Requested-With": "mirador" }, credentials: "same-origin", cache: "no-store" })
      .then(function (r) {
        if (!r.ok || r.redirected) { throw new Error(String(r.status)); }
        return r.text();
      })
      .then(function (html) {
        // Lu par DOMParser (aucun script n'y est exécuté) ; la page vient du
        // serveur (gabarit échappé).
        var doc = new DOMParser().parseFromString(html, "text/html");
        var neuf = doc.querySelector("#sr-direct"), ancien = ecran.querySelector("#sr-direct");
        if (!neuf || !ancien) { throw new Error("partie absente"); }
        ancien.replaceWith(document.importNode(neuf, true));
        if (pousser) { window.history.pushState(null, "", href); }
        if (doc.title) { document.title = doc.title; }
        apresRecharge();
      });
  }
  function memeVue(href) {
    var u = new URL(href, window.location.href);
    if (u.origin !== window.location.origin || u.pathname !== "/network-map") { return false; }
    return u.searchParams.get("vue") === new URLSearchParams(window.location.search).get("vue");
  }
  ecran.addEventListener("click", function (ev) {
    if (ev.defaultPrevented || ev.button !== 0 || ev.ctrlKey || ev.metaKey || ev.shiftKey || ev.altKey) { return; }
    var a = ev.target.closest("a");
    if (!a || !a.closest(".sr-svg, .sr-volet")) { return; }
    var href = a.getAttribute("href"); // lien SVG : href n'est pas une chaîne
    if (!href || !memeVue(href)) { return; }
    ev.preventDefault();
    charger(href, true).catch(function () { window.location.href = href; });
  });
  window.addEventListener("popstate", function () {
    if (window.location.pathname === "/network-map") {
      charger(window.location.href, false).catch(function () { window.location.reload(); });
    }
  });

  // --- Image PNG ------------------------------------------------------------------
  ecran.addEventListener("click", function (ev) {
    var a = ev.target.closest("[data-sr-png]");
    if (!a) { return; }
    ev.preventDefault();
    if (a.classList.contains("sr-occupe")) { return; }
    a.classList.add("sr-occupe");
    var nom = "mirador-schema.png";
    fetch(a.getAttribute("href"), { headers: { "X-Requested-With": "mirador" }, credentials: "same-origin", cache: "no-store" })
      .then(function (r) {
        if (!r.ok) { throw new Error(String(r.status)); }
        var m = /filename="([^"]+)\.svg"/.exec(r.headers.get("Content-Disposition") || "");
        if (m) { nom = m[1] + ".png"; }
        return r.text();
      })
      .then(function (texte) {
        return new Promise(function (ok, ko) {
          var img = new Image();
          img.onload = function () { ok(img); };
          img.onerror = function () { ko(new Error("image")); };
          img.src = "data:image/svg+xml;charset=utf-8," + encodeURIComponent(texte);
        });
      })
      .then(function (img) {
        // Deux fois plus fin que l'écran, borné (limites des navigateurs).
        var l = img.naturalWidth || 940, h = img.naturalHeight || 600;
        var e = Math.min(2, 16000 / Math.max(l, h), Math.sqrt(64e6 / (l * h)));
        var c = document.createElement("canvas");
        c.width = Math.round(l * e);
        c.height = Math.round(h * e);
        c.getContext("2d").drawImage(img, 0, 0, c.width, c.height);
        return new Promise(function (ok, ko) {
          c.toBlob(function (b) { if (b) { ok(b); } else { ko(new Error("png")); } }, "image/png");
        });
      })
      .then(function (blob) {
        var u = URL.createObjectURL(blob), lien = document.createElement("a");
        lien.href = u;
        lien.download = nom;
        document.body.appendChild(lien);
        lien.click();
        lien.remove();
        setTimeout(function () { URL.revokeObjectURL(u); }, 10000);
        var menu = a.closest("details");
        if (menu) { menu.open = false; }
      })
      .catch(function () {
        var p = a.querySelector("small");
        if (p) { p.textContent = a.getAttribute("data-txt-erreur"); }
      })
      .finally(function () { a.classList.remove("sr-occupe"); });
  });
  // Autres exports (simples liens) : le menu se ferme.
  ecran.addEventListener("click", function (ev) {
    var a = ev.target.closest(".sr-export > a:not([data-sr-png])");
    var menu = a && a.closest("details");
    if (menu) { setTimeout(function () { menu.open = false; }, 0); }
  });

  // Fenêtre redimensionnée : la largeur suit (zoom en % de la carte).
  // Pas encore touchée : tout le dessin reste montré.
  window.addEventListener("resize", function () {
    if (ajuste && !estPlein()) { ajuster(); } else if (zoom !== 1) { appliquer(); }
  });

  montrer();
  ajuster(); // téléphone : tout le dessin d'abord, « + » pour voir de près
})();

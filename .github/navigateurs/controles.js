// SPDX-License-Identifier: GPL-3.0-or-later
//
// Contrôles faits une fois, dans le premier navigateur de l'essai (SPEC § 561) :
//   - liens : tous ceux des pages mènent quelque part, ancres comprises ;
//   - accessibilité (axe-core) : noms des boutons, contrastes, titres, tableaux.
"use strict";
const fs = require("node:fs");

// Jamais ouverts : déconnexion, fichiers à télécharger.
const LIENS_LAISSES = /^\/logout|download|export|\.(csv|json|pdf|sh|ps1|txt|zip)$/;
// Blocs montrés selon le moment : mode administration fermé, alerte avec une
// courbe, réseau pas encore bloqué.
const ANCRES_PARFOIS = /#(mode-admin|graphique|bloquer)$/;
// Pages du même genre (même adresse, au nom ou au numéro près) : assez
// d'exemples. Les filtres se combinent à l'infini : quelques-uns par page.
const PAR_GENRE = 60, PAR_FILTRES = 3, PAR_PAGE_FILTREE = 20;
const DUREE_MAX = 60000;

const texte = (s) => s.replace(/&#(\d+);/g, (_, n) => String.fromCodePoint(n)).replace(/&#x([0-9a-f]+);/gi, (_, n) => String.fromCodePoint(parseInt(n, 16)))
  .replace(/&quot;/g, '"').replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&amp;/g, "&");

function decoder(s) { try { return decodeURIComponent(s); } catch { return s; } }

// assez : cette sorte d'adresse a déjà été suivie assez de fois.
// « /machines/pve1?periode=1h » et « /machines/nas?periode=6h » : même sorte.
function assez(u, vues) {
  const [chemin, args] = u.split("?"), m = chemin.split("/");
  const genre = m.slice(0, 2).join("/") + "/*".repeat(m.length - 2);
  const compter = (cle, max) => (vues[cle] = (vues[cle] || 0) + 1) > max;
  if (!args) { return compter(genre, PAR_GENRE); }
  return compter(genre + "?" + [...new URLSearchParams(args).keys()].sort().join(","), PAR_FILTRES) || compter(genre + "?", PAR_PAGE_FILTREE);
}

// liens suit les liens de page en page, à partir de departs. Sans ouvrir de
// fenêtre : la demande porte le cookie de session du contexte.
async function liens(contexte, base, departs, defaut) {
  const file = [...departs], vus = new Map(), vues = {}, ancres = [], fin = Date.now() + DUREE_MAX;
  for (const d of departs) { vus.set(d, { depuis: "départ" }); }
  let actifs = 0;
  const suivre = async () => {
    while (Date.now() < fin) {
      const u = file.shift();
      if (!u) {
        if (!actifs) { return; }
        await new Promise((r) => setTimeout(r, 20));
        continue;
      }
      actifs++;
      const page = vus.get(u);
      try {
        const r = await contexte.request.get(base + u, { timeout: 20000 });
        if (r.status() >= 400) { defaut(u, `${r.status()}, lien de ${page.depuis}`); continue; }
        if (!(r.headers()["content-type"] || "").includes("text/html")) { continue; }
        const html = await r.text();
        page.ids = new Set([...html.matchAll(/\s(?:id|name|data-onglet)="([^"]*)"/g)].map((m) => texte(m[1])));
        for (const [, brut] of html.matchAll(/<a\s[^>]*?href="([^"]*)"/g)) {
          const [adresse, ancre] = texte(brut).split("#");
          if (adresse && !/^\/(?!\/)/.test(adresse)) { continue; } // autre site, mailto:
          const cible = adresse || u;
          if (LIENS_LAISSES.test(cible.split("?")[0])) { continue; }
          if (ancre) { ancres.push([u, cible, decoder(ancre)]); }
          if (vus.has(cible)) { continue; }
          if (assez(cible, vues)) { continue; }
          vus.set(cible, { depuis: u });
          file.push(cible);
        }
      } catch (e) { defaut(u, "illisible : " + e.message.slice(0, 200)); } finally { actifs--; }
    }
  };
  await Promise.all(Array.from({ length: 6 }, suivre));
  const dits = new Set();
  for (const [depuis, cible, ancre] of ancres) {
    const ids = vus.get(cible)?.ids, cle = cible.split("?")[0] + "#" + ancre;
    if (ids && !ids.has(ancre) && !dits.has(cle) && !ANCRES_PARFOIS.test(cle)) {
      dits.add(cle);
      defaut(cible, `ancre #${ancre} absente, lien de ${depuis}`);
    }
  }
  const lues = [...vus.values()].filter((x) => x.ids).length;
  if (lues < 100) { defaut("/", `${lues} pages suivies seulement`); } // contrôle devenu aveugle
  console.log(`liens : ${vus.size} adresses, ${lues} pages, ${ancres.length} ancres${file.length ? `, ${file.length} pas vues (temps écoulé)` : ""}`);
}

// Voulu ainsi, vérifié à la main (SPEC § 556).
const VOULU = [
  // Lien ou case dans le titre d'un bloc repliable : les deux s'utilisent au clavier.
  { regle: "nested-interactive", html: /^<summary/ },
  // Colonne de boutons : son nom est dans « aria-label », lu à voix haute.
  { regle: "empty-table-header", html: /^<th [^>]*aria-label="[^"]/ },
  // Dernière ligne du menu, à moitié sortie du cadre qui défile.
  { regle: "target-size", html: /^<button [^>]*class="modifier-menu"/ },
];

// accessibilite : axe-core dans chaque page. contexte doit être ouvert avec
// « bypassCSP » : la page interdit les scripts ajoutés, ce qui est le but.
async function accessibilite(contexte, base, pages, defaut) {
  const axe = fs.readFileSync(require.resolve("axe-core/axe.min.js"), "utf8");
  const file = [...pages], dits = {};
  await Promise.all(Array.from({ length: 3 }, async () => {
    const p = await contexte.newPage();
    for (let u; (u = file.shift());) {
      await p.goto(base + u, { waitUntil: "load" });
      await p.waitForTimeout(250);
      await p.evaluate(axe);
      const fautes = await p.evaluate(() => window.axe.run(document, { resultTypes: ["violations"],
        runOnly: ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa", "best-practice"] })
        .then((r) => r.violations.flatMap((v) => v.nodes.map((n) => ({ regle: v.id, aide: v.help, ou: n.target.join(" "), html: n.html.replace(/\s+/g, " ").slice(0, 200),
          detail: n.failureSummary.replace(/\s+/g, " ").slice(0, 250) })))));
      for (const f of fautes) {
        if (VOULU.some((v) => v.regle === f.regle && v.html.test(f.html))) { continue; }
        // Même faute sur toutes les pages (menu, tête) : dite une fois.
        if ((dits[f.regle + f.html] ||= u) === u) { defaut(u, `accessibilité, ${f.aide} (${f.regle}) : ${f.ou} ${f.html}\n  ${f.detail}`); }
      }
    }
    await p.close();
  }));
  console.log(`accessibilité : ${pages.length} pages`);
}

module.exports = { liens, accessibilite };

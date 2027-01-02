// SPDX-License-Identifier: GPL-3.0-or-later
//
// Essai de l'interface dans Firefox et dans WebKit, le moteur de Safari
// (SPEC § 528). Lancé par la tâche « navigateurs » de la CI contre le serveur de
// démonstration (données inventées, internal/server/demo_test.go).
//
//   node essai.js ADRESSE FICHIER_DU_SECRET_2FA NAVIGATEUR...
//   node essai.js 127.0.0.1:18080 /tmp/secret firefox webkit
//
// DEMO_OIDC=http://localhost:18444,https://127.0.0.1:18443 : essaie aussi la
// connexion unique avec un fournisseur d'un autre site (SPEC § 625).
// CAPTURES=dossier : garde aussi une image de chaque page.
//
// Liste tous les défauts trouvés, puis sort en erreur (code 1) s'il y en a.
"use strict";
const { execFileSync } = require("node:child_process");
const crypto = require("node:crypto");
const fs = require("node:fs");
const http = require("node:http");
const http2 = require("node:http2");
const os = require("node:os");
const path = require("node:path");
const vm = require("node:vm");
const playwright = require("playwright");
const controles = require("./controles.js");

const [adresse, fichierSecret, ...navigateurs] = process.argv.slice(2);
const captures = process.env.CAPTURES || "";
// DEMO_OIDC=FOURNISSEUR,INTERFACE, donné aussi à la démonstration : essai de la
// connexion unique. Le fournisseur (http://localhost:…) est un autre site que
// l'interface (https://127.0.0.1:…). Absent : cet essai est sauté.
const [fournisseur, interfaceSSO] = (process.env.DEMO_OIDC || "").split(",");
const [hote, port] = adresse.split(":");

// Pages principales. S'y ajoutent la fiche d'une alerte et celle d'un incident,
// dont le numéro est lu dans la liste.
const PAGES = ["/", "/alerts", "/incidents", "/machines", "/machines/pve1", "/containers", "/probes", "/applications", "/logs", "/events",
  "/cybersecurity", "/crowdsec", "/blocked-flows", "/network-map", "/tunnels", "/tasks", "/backups", "/updates", "/bandwidth", "/web-traffic", "/web-traffic/requests", "/dashboards",
  "/rules", "/wall", "/settings", "/settings/backups", "/settings/notifications", "/account"];
// Téléphone (comme un iPhone pour WebKit), tablette, ordinateur.
const LARGEURS = [390, 768, 1400];

const defauts = [];
const hauteurs = {}; // hauteur de chaque page, par navigateur
function defaut(nav, ou, quoi) {
  defauts.push(`${nav} ${ou} : ${quoi}`);
  console.log(`DÉFAUT ${nav} ${ou} : ${quoi}`);
}

// En https comme chez soi : sans lui, Safari ne garde pas le cookie de session
// (« Secure »). Certificat jetable, écrit dans un dossier effacé tout de suite.
// coupure : le relais répond 502 à tout, comme un proxy quand Mirador redémarre.
// coupureVoulue : pendant cet essai, un 502 n'est pas un défaut.
let coupure = false, coupureVoulue = false;
// enCours : requêtes sans réponse complète, pour comprendre une page bloquée.
const enCours = new Map(), sessions = new Set();
let numeroRequete = 0;
// HTTP/2, comme le proxy conseillé (docs/proxy-inverse.md) : en HTTP/1.1, un
// navigateur n'ouvre que 6 connexions par site, et chaque page en direct en
// garde deux : trois fenêtres en direct bloquent la suivante (SPEC § 601).
function ouvrirHTTPS() {
  const dossier = fs.mkdtempSync(path.join(os.tmpdir(), "essai-"));
  const cle = path.join(dossier, "cle.pem"), cert = path.join(dossier, "cert.pem");
  execFileSync("openssl", ["req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes", "-days", "1",
    "-subj", "/CN=127.0.0.1", "-addext", "subjectAltName=IP:127.0.0.1", "-keyout", cle, "-out", cert], { stdio: "ignore" });
  const options = { key: fs.readFileSync(cle), cert: fs.readFileSync(cert) };
  fs.rmSync(dossier, { recursive: true });
  const serveur = http2.createSecureServer({ ...options, allowHTTP1: true }, (q, r) => {
    if (coupure) { q.resume(); r.writeHead(502, { "Content-Type": "text/plain" }); r.end("Bad Gateway"); return; }
    const no = ++numeroRequete, dit = { url: q.url, qui: (q.headers["user-agent"] || "").split(" ").pop(), le: Date.now(), statut: 0 };
    enCours.set(no, dit);
    // « :path », « :authority »… : propres à HTTP/2, inconnus de Mirador.
    const entetes = Object.fromEntries(Object.entries(q.headers).filter(([k]) => k[0] !== ":"));
    entetes.host = q.headers[":authority"] || q.headers.host;
    const suite = http.request({ host: hote, port, method: q.method, path: q.url, headers: entetes }, (s) => {
      dit.statut = s.statusCode;
      for (const k of ["connection", "keep-alive", "transfer-encoding"]) { delete s.headers[k]; } // interdits en HTTP/2
      r.writeHead(s.statusCode, s.headers);
      s.pipe(r);
    });
    suite.on("error", () => (r.stream || r).destroy());
    r.on("close", () => { enCours.delete(no); suite.destroy(); }); // flux /changes : fermé avec la page
    q.pipe(suite);
  });
  serveur.on("session", (x) => { sessions.add(x); x.on("close", () => sessions.delete(x)); });
  return new Promise((ok) => serveur.listen(interfaceSSO ? Number(new URL(interfaceSSO).port) : 0, "127.0.0.1", () => ok(serveur)));
}

// Code 2FA de l'heure donnée (RFC 6238).
function code2FA(secret, pas) {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  const bits = [...secret].map((c) => alphabet.indexOf(c).toString(2).padStart(5, "0")).join("");
  const cle = Buffer.from(bits.match(/.{8}/g).map((x) => parseInt(x, 2)));
  const m = Buffer.alloc(8);
  m.writeBigUInt64BE(BigInt(pas));
  const h = crypto.createHmac("sha1", cle).update(m).digest(), o = h[19] & 15;
  return String((h.readUInt32BE(o) & 0x7fffffff) % 1e6).padStart(6, "0");
}

// La démonstration écrit le secret 2FA en dernier : elle est alors prête.
async function attendreDemo() {
  for (const fin = Date.now() + 8 * 60000; Date.now() < fin;) {
    if (fs.existsSync(fichierSecret) && fs.statSync(fichierSecret).size > 0) {
      const ok = await fetch(`http://${adresse}/login`, { redirect: "manual" }).then((r) => r.status === 200, () => false);
      if (ok) { return fs.readFileSync(fichierSecret, "utf8").trim(); }
    }
    await new Promise((r) => setTimeout(r, 500));
  }
  throw new Error("la démonstration ne répond pas");
}

// fauxFournisseur : connexion unique (OpenID Connect) réduite au nécessaire.
// qui : la personne qui se connecte ; page : il montre sa page avec un bouton
// (sinon il renvoie aussitôt, comme quand on y est déjà connecté).
const sso = { qui: {}, page: true, nonce: "" };
function fauxFournisseur() {
  const { publicKey, privateKey } = crypto.generateKeyPairSync("rsa", { modulusLength: 2048 });
  const b64 = (x) => Buffer.from(JSON.stringify(x)).toString("base64url");
  const json = (r, x) => { r.writeHead(200, { "Content-Type": "application/json" }); r.end(JSON.stringify(x)); };
  const serveur = http.createServer((q, r) => {
    const u = new URL(q.url, fournisseur);
    if (u.pathname === "/.well-known/openid-configuration") {
      json(r, { issuer: fournisseur, authorization_endpoint: fournisseur + "/auth", token_endpoint: fournisseur + "/token", jwks_uri: fournisseur + "/jwks" });
    } else if (u.pathname === "/jwks") {
      json(r, { keys: [{ ...publicKey.export({ format: "jwk" }), kid: "essai", alg: "RS256", use: "sig" }] });
    } else if (u.pathname === "/token") {
      q.resume();
      const t = Math.floor(Date.now() / 1000);
      const corps = b64({ alg: "RS256", kid: "essai" }) + "." + b64({ iss: fournisseur, aud: "mirador", iat: t, exp: t + 300, nonce: sso.nonce, ...sso.qui });
      json(r, { access_token: "essai", token_type: "Bearer", id_token: corps + "." + crypto.sign("sha256", Buffer.from(corps), privateKey).toString("base64url") });
    } else if (u.pathname === "/auth" || u.pathname === "/ok") {
      if (u.searchParams.has("nonce")) { sso.nonce = u.searchParams.get("nonce"); }
      const etat = encodeURIComponent(u.searchParams.get("state"));
      if (u.pathname === "/auth" && sso.page) {
        r.writeHead(200, { "Content-Type": "text/html" });
        r.end(`<!doctype html><title>Fournisseur</title><a id="ok" href="/ok?state=${etat}">Continuer</a>`);
      } else { r.writeHead(302, { Location: `${interfaceSSO}/login/oidc/callback?code=essai&state=${etat}` }); r.end(); }
    } else { r.writeHead(404); r.end(); }
  });
  return new Promise((ok) => serveur.listen(Number(new URL(fournisseur).port), "localhost", () => ok(serveur)));
}

let dernierPas = 0;
// codeSuivant : tape le prochain code 2FA jamais servi.
async function codeSuivant(p, champ, secret) {
  for (;;) {
    const pas = Math.floor(Date.now() / 30000);
    const choisi = Math.max(pas, dernierPas + 1);
    if (choisi <= pas + 1) { dernierPas = choisi; await p.fill(champ, code2FA(secret, choisi)); return; }
    await p.waitForTimeout(1000);
  }
}
// connecter : par le vrai formulaire. Un code 2FA ne sert qu'une fois : chaque
// navigateur prend le suivant (le serveur accepte 30 s d'avance).
async function connecter(contexte, base, secret) {
  const p = await contexte.newPage();
  await p.goto(base + "/login");
  await p.fill("[name=nom]", "admin");
  await p.fill("[name=mot_de_passe]", "une longue phrase de passe");
  await p.click("form button:not([type=button])");
  await p.waitForSelector("[name=code]");
  await codeSuivant(p, "[name=code]", secret);
  await p.keyboard.press("Enter");
  await p.waitForURL((u) => !u.pathname.startsWith("/login"));
  await p.close();
}

// Écrit par Firefox quand il saute l'animation d'un changement de page parce que
// sa fenêtre est cachée (ici, plusieurs s'ouvrent ensemble). Sans effet.
const SANS_EFFET = /Skipped ViewTransition due to document being hidden/;
// surveiller : erreurs de script, règles de sécurité (CSP) refusées, fichiers absents.
function surveiller(nav, p, ou) {
  p.on("pageerror", (e) => defaut(nav, ou(), "script : " + e.message));
  p.on("console", (m) => { if (coupureVoulue && /status of 502/.test(m.text())) { return; } if (m.type() === "error" && !SANS_EFFET.test(m.text())) { defaut(nav, ou(), "console : " + m.text().slice(0, 300)); } });
  p.on("response", (r) => { if (r.status() >= 400 && !(coupureVoulue && r.status() === 502)) { defaut(nav, ou(), `${r.status()} ${new URL(r.url()).pathname}`); } });
}

async function numero(p, base, liste, motif) {
  await p.goto(base + liste);
  return p.evaluate((m) => [...document.querySelectorAll("a[href]")].map((a) => a.pathname).find((x) => new RegExp(m).test(x)), motif);
}

// pageBloquee : où en est une page qui ne finit pas de s'ouvrir, et ce que le
// serveur n'a pas fini d'envoyer (statut 0 : pas encore de réponse).
async function pageBloquee(p) {
  const etat = await Promise.race([p.evaluate(() => document.readyState + " " + location.pathname).catch((e) => "illisible : " + e.message.split("\n")[0]),
    new Promise((ok) => setTimeout(ok, 3000, "pas de réponse de la page"))]);
  return `page : ${etat} ; en cours : ${[...enCours.values()].map((x) => `${x.url} (${x.qui}, statut ${x.statut}, ${Math.round((Date.now() - x.le) / 1000)} s)`).join(", ") || "rien"}`;
}

// passerLesPages : chaque page à une largeur donnée.
async function passerLesPages(nav, navigateur, etat, base, largeur, pages) {
  const contexte = await navigateur.newContext({ storageState: etat, ignoreHTTPSErrors: true, locale: "fr-FR", viewport: { width: largeur, height: 850 },
    // Firefox ne sait pas faire « comme un téléphone » : seulement la largeur.
    ...(largeur < 700 && nav !== "firefox" ? { isMobile: true, hasTouch: true } : {}) });
  let p = await contexte.newPage(), ou = "";
  surveiller(nav, p, () => ou);
  for (const page of pages) {
    ou = `${page} ${largeur} px`;
    let r;
    try {
      r = await p.goto(base + page, { waitUntil: "load" });
    } catch (e) {
      defaut(nav, ou, `page bloquée : ${e.message.split("\n")[0]} ; ${await pageBloquee(p)}`);
      await p.close(); // page neuve pour la suite : les autres pages sont essayées aussi
      p = await contexte.newPage();
      surveiller(nav, p, () => ou);
      continue;
    }
    if (r.status() !== 200) { defaut(nav, ou, "statut " + r.status()); continue; }
    if (new URL(p.url()).pathname !== page) { defaut(nav, ou, "renvoyée vers " + p.url()); continue; }
    await p.waitForTimeout(250); // scripts : tableaux en cartes, courbes
    const vu = await p.evaluate(() => {
      const de = document.documentElement, large = de.clientWidth;
      // Le premier élément qui sort de l'écran, s'il n'est pas dans un bloc qui défile.
      const defile = (e) => { for (let x = e.parentElement; x && x !== document.body; x = x.parentElement) { if (getComputedStyle(x).overflowX !== "visible") { return true; } } return false; };
      const fautif = de.scrollWidth <= large ? null : [...document.querySelectorAll("body *")].find((e) => e.getBoundingClientRect().right > large + 1 && !defile(e));
      return { haut: de.scrollHeight, depasse: de.scrollWidth - large, fautif: fautif ? fautif.tagName + "." + fautif.className : "",
        titre: !!document.querySelector("h1"), style: getComputedStyle(document.body).fontFamily,
        vides: [...document.querySelectorAll(".graphe .uplot canvas")].filter((c) => !c.width || !c.height).length };
    });
    // Au doigt (WebKit seulement), les boutons sont plus hauts : pas comparable.
    if (largeur >= 700) { (hauteurs[ou] ||= {})[nav] = vu.haut; }
    if (vu.depasse > 0) { defaut(nav, ou, `déborde de ${vu.depasse} px (${vu.fautif})`); }
    if (!vu.titre && page !== "/wall") { // écran mural : ni menu ni titre
      defaut(nav, ou, "pas de titre");
    }
    if (vu.vides) { defaut(nav, ou, `${vu.vides} courbes vides`); }
    if (captures) { await p.screenshot({ path: path.join(captures, `${nav}-${largeur}${page.replace(/\W+/g, "_")}.jpg`), type: "jpeg", quality: 60, fullPage: page !== "/wall" }); }
  }
  await contexte.close();
}

// etatPage : de quoi comprendre un geste raté.
async function etatPage(p, reponse) {
  const vu = await p.evaluate(() => ({ chargement: document.readyState, visible: document.visibilityState, titre: document.querySelector("h1")?.innerText,
    fenetre: document.querySelector("dialog[open]")?.id, menus: [...document.querySelectorAll("details.menu-silence")].map((e) => e.outerHTML.slice(0, 200)),
    alerte: document.querySelector("#alerte-suivi")?.innerText.slice(0, 300), haut: document.documentElement.outerHTML.length }));
  return `réponse du serveur : ${reponse() || "aucune"} ; ${JSON.stringify(vu)}`;
}

// gestes : ce qu'une simple ouverture ne montre pas.
async function gestes(nav, navigateur, etat, base, alerte) {
  const contexte = await navigateur.newContext({ storageState: etat, ignoreHTTPSErrors: true, locale: "fr-FR", viewport: { width: 1400, height: 850 } });
  const p = await contexte.newPage();
  p.setDefaultTimeout(15000);
  let ou = "gestes";
  surveiller(nav, p, () => ou);
  let derniere = ""; // dernière page rendue par le serveur
  p.on("response", (x) => { if (x.request().isNavigationRequest()) { derniere = `${x.status()} ${new URL(x.url()).pathname}`; } });
  const r = () => derniere;
  const essai = async (nom, f) => {
    ou = nom;
    try { await f(); console.log(`${nav} ${nom} : bon`); } catch (e) {
      // Message entier : Playwright y dit ce qui gênait (bouton absent, caché, couvert…).
      // Puis ce que la page contenait : sans ça, un raté qu'on ne revoit pas
      // chez soi (Firefox, le 30/12) ne s'explique jamais.
      const vu = await etatPage(p, r).catch((x) => "illisible : " + x.message);
      defaut(nav, nom, `${e.message.slice(0, 3000)}\n  page : ${p.url()}\n  ${vu}`);
    }
  };
  await essai("mise à jour toute seule", async () => {
    const flux = p.waitForResponse((r) => new URL(r.url()).pathname === "/changes");
    await p.goto(base + alerte);
    if ((await flux).status() !== 200) { throw new Error("flux refusé"); }
    await p.waitForTimeout(500);
    await p.evaluate(() => { document.querySelector("#alerte-suivi").firstElementChild.temoin = true; });
    // Un autre onglet acquitte l'alerte : cette page doit suivre. Un changement
    // qui se voit dans le bloc, sinon il n'y a rien à remplacer.
    const q = await contexte.newPage();
    const suivi = (acquittee) => p.waitForFunction((a) => {
      const b = document.querySelector("#alerte-suivi");
      return !b.firstElementChild.temoin && !!b.querySelector('input[value="reprendre"]') === a;
    }, acquittee, { timeout: 12000 });
    await q.goto(base + alerte);
    await q.click(".actions-tete-alerte details.menu-silence summary");
    await q.click('.actions-tete-alerte button[name=duree_ack][value="4h"]');
    await suivi(true);
    await q.goto(base + alerte);
    await q.click('#alerte-suivi form:has(input[value="reprendre"]) button');
    await suivi(false);
    await q.close();
  });
  await essai("thèmes de jour et de nuit", async () => {
    const fond = () => p.evaluate(() => getComputedStyle(document.body).backgroundColor);
    await p.goto(base + "/account");
    await p.click(".menu-compte > summary");
    await p.click('button[name=theme][value=clair]');
    await p.waitForTimeout(400);
    const jour = await fond();
    await p.click('button[name=theme][value=sombre]');
    await p.waitForTimeout(400);
    if (jour === await fond()) { throw new Error("même fond : " + jour); }
    await p.click('button[name=theme][value=auto]');
    await p.waitForTimeout(400);
  });
  await essai("courbes", async () => {
    // Une règle « oui ou non » n'a pas de courbe : la première alerte qui en a une.
    await p.goto(base + "/alerts");
    const alertes = await p.evaluate(() => [...new Set([...document.querySelectorAll("a[href]")].map((a) => a.pathname))].filter((x) => /^\/alerts\/\d+$/.test(x)));
    for (const a of alertes) {
      await p.goto(base + a);
      if (await p.locator('#graphique [data-courbe="apercu"]').count()) { break; }
    }
    await p.locator("#graphique").scrollIntoViewIfNeeded(); // dessinée quand elle approche de l'écran
    await p.waitForFunction(() => [...document.querySelectorAll("#graphique canvas")].some((c) => c.width > 100 && c.height > 50));
  });
  await essai("recherche rapide (Ctrl+K)", async () => {
    await p.goto(base + "/alerts");
    await p.keyboard.press("Control+k");
    await p.waitForSelector("dialog[open]");
    await p.keyboard.type("pve1");
    await p.waitForFunction(() => /pve1/.test(document.querySelector("dialog[open]").innerText));
    // Chrome vide d'abord le champ ; les autres ferment tout de suite.
    await p.keyboard.press("Escape");
    if (await p.locator("dialog[open]").count()) { await p.keyboard.press("Escape"); }
    await p.waitForFunction(() => !document.querySelector("dialog[open]"));
  });
  await essai("menu d'une alerte", async () => {
    await p.goto(base + alerte);
    await p.click(".actions-tete-alerte details.menu-silence summary");
    await p.waitForSelector(".actions-tete-alerte details.menu-silence[open] form button");
    await p.keyboard.press("Escape");
    await p.waitForFunction(() => !document.querySelector("details.menu-silence[open]"));
  });
  // Une fiche ouverte dans deux onglets (SPEC § 572) : le second envoi est
  // arrêté, la saisie reste, « Prendre ces valeurs » met celle du serveur.
  await essai("fiche modifiée dans deux onglets", async () => {
    const forme = 'main form:has(input[name=action][value="notes"])', texte = forme + " textarea", envoyer = forme + " button:not([type=button])";
    const ouvrir = async (x) => {
      await x.goto(base + "/machines/pve1");
      await x.evaluate((s) => { for (let d = document.querySelector(s).closest("details"); d; d = d.parentElement.closest("details")) { d.open = true; } }, texte);
    };
    const q = await contexte.newPage();
    await ouvrir(p);
    await ouvrir(q);
    await p.fill(texte, `Premier onglet ${nav}`);
    await p.click(envoyer);
    await p.waitForSelector("main > .message:not(.erreur)");
    await q.fill(texte, "Second onglet");
    await q.click(envoyer);
    await q.waitForSelector(forme + " .garde-saisie");
    if (await q.inputValue(texte) !== "Second onglet") { throw new Error("saisie perdue"); }
    await q.click(forme + " .garde-saisie button"); // Prendre ces valeurs
    if (await q.inputValue(texte) !== `Premier onglet ${nav}`) { throw new Error("valeur du serveur pas prise"); }
    await q.close();
  });
  // Mirador coupé au moment d'enregistrer (SPEC § 573) : la page et la saisie
  // restent, « Réessayer » envoie quand il répond de nouveau.
  await essai("serveur coupé à l'enregistrement", async () => {
    const forme = 'main form:has(input[name=action][value="notes"])', texte = forme + " textarea", boite = "dialog.serveur-absent[open]", saisie = `Après la coupure ${nav}`;
    await p.goto(base + "/machines/pve1");
    await p.evaluate((s) => { for (let d = document.querySelector(s).closest("details"); d; d = d.parentElement.closest("details")) { d.open = true; } }, texte);
    await p.fill(texte, saisie);
    try {
      coupure = coupureVoulue = true;
      await p.click(forme + " button:not([type=button])");
      await p.waitForSelector(boite);
      if (await p.inputValue(texte) !== saisie) { throw new Error("saisie perdue"); }
      await p.click(boite + " button:not(.secondaire)");
      await p.waitForFunction((s) => /Toujours pas/.test(document.querySelector(s).innerText), boite);
    } finally { coupure = false; }
    await p.click(boite + " button:not(.secondaire)");
    await p.waitForSelector("main > .message:not(.erreur)");
    if (await p.inputValue(texte) !== saisie) { throw new Error("saisie pas enregistrée"); }
    coupureVoulue = false;
  });
  // Recherche sans recharger (SPEC § 574) : même page, champ gardé.
  await essai("recherche sans recharger la page", async () => {
    await p.goto(base + "/rules");
    await p.evaluate(() => { window.memePage = true; });
    await p.click("input[data-envoi-frappe]");
    await p.keyboard.type("zfs", { delay: 60 });
    await p.waitForFunction(() => location.search === "?q=zfs");
    const r = await p.evaluate(() => [window.memePage, document.activeElement.value, document.querySelectorAll("[data-zone-recherche=liste] .liste-regles tbody tr").length]);
    if (r[0] !== true || r[1] !== "zfs" || !r[2]) { throw new Error("page rechargée, champ perdu ou liste vide : " + r); }
  });
  // Action en bas de page (SPEC § 574) : on y reste, le résultat est à l'écran.
  await essai("même endroit après une action", async () => {
    const action = async (valeur) => {
      await p.goto(base + "/rules");
      const avant = await p.evaluate((v) => {
        const b = [...document.querySelectorAll(`form[action="/rules/action"] button[value="${v}"]`)].pop();
        for (let d = b.closest("details"); d; d = d.parentElement.closest("details")) { d.open = true; }
        window.scrollTo(0, b.closest("tr").getBoundingClientRect().top + window.scrollY - 300);
        b.id = "essai-place";
        return window.scrollY;
      }, valeur);
      if (avant < 300) { throw new Error("page trop courte pour cet essai : " + avant); }
      await Promise.all([p.waitForEvent("load"), p.click("#essai-place")]);
      await p.waitForSelector(".avis-bas");
      const apres = await p.evaluate(() => window.scrollY);
      if (Math.abs(apres - avant) > 200) { throw new Error(`place perdue : ${avant} puis ${apres}`); }
    };
    await action("desactiver");
    await action("activer");
  });
  // Blocs rechargés et flux en direct (revue du 02/01/2027). rechargerBloc : ce
  // que fait la mise à jour en fond (js/03) quand le bloc a changé.
  const rechargerBloc = (id) => p.evaluate(async (x) => {
    const page = new DOMParser().parseFromString(await (await fetch(location.href)).text(), "text/html");
    const b = document.getElementById(x), ouverts = {};
    b.querySelectorAll("details[data-cle]").forEach((d) => { ouverts[d.getAttribute("data-cle")] = d.open; });
    b.innerHTML = page.getElementById(x).innerHTML;
    b.querySelectorAll("details[data-cle]").forEach((d) => { d.open = ouverts[d.getAttribute("data-cle")]; });
    document.dispatchEvent(new Event("mirador:fragment"));
  }, id);
  await essai("machines cochées après un rechargement", async () => {
    await p.goto(base + "/machines?vue=liste");
    await rechargerBloc("machines-groupes");
    const etatBarre = await p.evaluate(() => {
      const c = document.querySelector("input[data-masse]");
      c.checked = true;
      c.dispatchEvent(new Event("change", { bubbles: true }));
      const b = document.querySelector("[data-barre-masse]");
      return { cachee: b.classList.contains("cachee"), texte: b.querySelector("[data-masse-nombre]").textContent };
    });
    if (etatBarre.cachee || !etatBarre.texte.startsWith("1 ")) { throw new Error("barre restée cachée : " + JSON.stringify(etatBarre)); }
  });
  await essai("projets repliés après une recherche", async () => {
    await p.goto(base + "/containers?vue=projet");
    const ouverts = () => p.evaluate(() => [...document.querySelectorAll("details[data-groupe-ct]")].map((d) => d.open).join());
    const avant = await ouverts();
    if (!/false/.test(avant)) { throw new Error("aucun projet replié dans la démonstration : " + avant); }
    await p.fill("[data-chercher-ct]", "a");
    await rechargerBloc("ct-liste");
    await p.fill("[data-chercher-ct]", "");
    const apres = await ouverts();
    if (apres !== avant) { throw new Error(`avant ${avant}, après ${apres}`); }
  });
  await essai("filtre d'un tableau gardé pendant une recherche", async () => {
    await p.goto(base + "/machines?vue=liste");
    await p.evaluate(() => localStorage.setItem("mirador.machines.affichage", "tableau")); // au lieu des tuiles
    await p.reload();
    await p.fill("input.filtre-tableau", "pve1");
    await p.waitForFunction(() => /[?&]ft-/.test(location.search));
    await p.fill("input[data-envoi-frappe]", "pve");
    await p.waitForFunction(() => /[?&]q=pve/.test(location.search));
    await p.evaluate(() => localStorage.removeItem("mirador.machines.affichage"));
    if (!/[?&]ft-/.test(p.url())) { throw new Error("filtre parti de l'adresse : " + p.url()); }
  });
  await essai("débits triés dans l'ordre", async () => {
    await p.goto(base + "/account");
    const ordre = await p.evaluate(() => {
      const t = document.createElement("table");
      t.innerHTML = "<thead><tr><th>Débit</th></tr></thead><tbody>" + ["12 Mbit/s", "900 kbit/s", "1,2 Gbit/s", "3 Mbit/s"].map((x) => `<tr><td>${x}</td></tr>`).join("") + "</tbody>";
      document.querySelector("main").appendChild(t);
      document.dispatchEvent(new Event("mirador:fragment"));
      t.querySelector("th button").click();
      return [...t.tBodies[0].rows].map((r) => r.textContent).join();
    });
    if (ordre !== "900 kbit/s,3 Mbit/s,12 Mbit/s,1,2 Gbit/s") { throw new Error(ordre); }
  });
  // Flux remplacé par un faux : l'essai choisit ce qui arrive, et quand.
  await p.addInitScript(() => {
    window.fauxFlux = [];
    window.fluxChangements = []; // ceux de /changes : window.annoncer("sondes")
    window.annoncer = (sujets) => window.fluxChangements.forEach((x) => (x.suite.change || []).forEach((f) => f({ data: sujets })));
    window.EventSource = class {
      constructor(u) { this.readyState = 1; this.suite = {}; (String(u).startsWith("/changes") ? window.fluxChangements : window.fauxFlux).push(this); }
      addEventListener(n, f) { (this.suite[n] = this.suite[n] || []).push(f); }
      close() { this.readyState = 2; }
      emettre(n, d) { (this.suite[n] || []).forEach((f) => f({ data: JSON.stringify(d) })); }
    };
  });
  await essai("logs en direct gardés pendant une lecture", async () => {
    await p.goto(base + "/logs");
    await p.click("[data-logs-direct]");
    const vu = await p.evaluate(() => {
      const flux = window.fauxFlux[window.fauxFlux.length - 1], t = Date.now();
      const ouvrir = document.querySelector("[data-logs-ouvrir]");
      (ouvrir.querySelector(".logs-bascule") || ouvrir).click(); // ligne ouverte : les suivantes attendent
      let n = 0;
      for (let lot = 0; lot < 25; lot++) {
        const lignes = [];
        for (let i = 0; i < 100; i++) { n++; lignes.unshift({ t: t + n, heure: "N" + n, host: "h", msg: "m" + n }); }
        flux.emettre("lignes", { lignes }); // le serveur donne la plus récente d'abord
      }
      document.querySelector("[data-logs-nouvelles]").click();
      const l = [...document.querySelectorAll("tr.logs-ligne-log")].map((x) => x.cells[0].textContent.trim()).filter((x) => x[0] === "N").map((x) => +x.slice(1));
      return { haut: l[0], nombre: l.length, ordre: l.every((x, i) => !i || x === l[i - 1] - 1) };
    });
    if (vu.haut !== 2500 || !vu.ordre) { throw new Error("lignes mal rangées : " + JSON.stringify(vu)); }
  });
  await essai("requêtes en direct sans doublon", async () => {
    await p.goto(base + "/web-traffic/requests");
    await p.waitForFunction(() => window.fauxFlux.length > 0);
    const vu = await p.evaluate(async () => {
      const dernier = () => window.fauxFlux[window.fauxFlux.length - 1], t = Date.now();
      const l = (n) => ({ t: t + n * 1000, m: "web1", s: "site.example.org", me: "GET", ch: "/p" + n, c: 200, d: 0.1, o: 10, cl: "192.0.2.4", l: "Chrome,=1+1" });
      dernier().emettre("debut", { machines: ["web1"], max: 900, lignes: [l(1), l(2)] });
      document.querySelector("[data-rq-pause]").click();
      dernier().emettre("point", { n: 2, vues: 2, lignes: [l(3), l(4)] });
      // Coupure pendant la pause, puis changement de filtre : les dernières
      // secondes sont renvoyées à chaque fois.
      dernier().emettre("debut", { machines: ["web1"], max: 900, lignes: [l(1), l(2), l(3), l(4)] });
      const nb = window.fauxFlux.length;
      [...document.querySelectorAll("a.rq-f")].find((x) => x.textContent === "GET").click();
      for (let i = 0; i < 100 && window.fauxFlux.length === nb; i++) { await new Promise((ok) => setTimeout(ok, 100)); }
      dernier().emettre("debut", { machines: ["web1"], max: 900, lignes: [l(1), l(2), l(3), l(4)] });
      document.querySelector("[data-rq-reprendre]").click();
      return [...document.querySelectorAll("[data-rq-lignes] tr")].map((x) => x.querySelector(".rq-ch").textContent).join();
    });
    if (vu !== "/p4,/p3,/p2,/p1") { throw new Error(vu); }
    // Export : « ; » et titres lisibles, comme les exports du serveur.
    const [fichier] = await Promise.all([p.waitForEvent("download"), p.click("[data-rq-csv]")]);
    const csv = fs.readFileSync(await fichier.path(), "utf8").split("\r\n");
    if (!/^.?Heure;Machine;Site;Méthode;/.test(csv[0]) || !/;web1;site\.example\.org;GET;\/p1;200;100;/.test(";" + csv[1].replace(/^[^;]*;/, ""))) { throw new Error("export : " + csv.slice(0, 2).join(" / ")); }
    if (!csv[1].includes("Chrome,'=1+1")) { throw new Error("formule laissée dans l'export : " + csv[1]); }
  });
  // Mise à jour en fond (SPEC § 625) : jamais pendant une saisie, une lecture
  // ou une recherche. enFond : ce que la page relue en fond reçoit à la place.
  let enFond = null;
  await p.route((u) => u.pathname === "/probes", async (x) => {
    if (!enFond || !x.request().headers()["x-mirador-fond"]) {
      // Mode administration fermé : le code est demandé à chaque action.
      const rep = await x.fetch();
      await x.fulfill({ response: rep, body: (await rep.text()).replace(/data-mode-admin-reste="\d+"/, 'data-mode-admin-reste="0"') });
      return;
    }
    const change = enFond;
    enFond = null;
    await change(x);
  });
  // blocChange : la liste des sondes a changé, ses lignes sont toutes neuves.
  const blocChange = async (x) => {
    const rep = await x.fetch();
    await x.fulfill({ response: rep, body: (await rep.text()).replace(/id="sondes-liste"[^>]*>/, (d) => d + '<p class="essai-neuf"></p>') });
  };
  await essai("code 2FA demandé pendant une mise à jour du bloc", async () => {
    await p.goto(base + "/probes");
    await p.evaluate(() => { document.querySelector("#sondes-liste button[data-code]").click(); });
    await p.waitForSelector("dialog[open]");
    enFond = blocChange;
    await p.evaluate(() => window.annoncer("sondes"));
    await p.waitForTimeout(3500); // repris toutes les 2 s
    if (await p.locator(".essai-neuf").count()) { throw new Error("bloc remplacé sous la boîte du code"); }
    // Annulé : le bloc suit de nouveau.
    await p.click("dialog[open] button.secondaire");
    await p.waitForSelector(".essai-neuf", { state: "attached", timeout: 8000 });
    // Formulaire parti quand même (autre cause) : la page le dit.
    await p.evaluate(() => document.querySelector("#sondes-liste button[data-code]").click());
    await p.waitForSelector("dialog[open]");
    await p.evaluate(() => document.querySelector("#sondes-liste").replaceChildren());
    await p.fill("dialog[open] input:not([hidden])", "000000");
    await p.click("dialog[open] button:not(.secondaire)");
    await p.waitForSelector("[data-envoi-perdu]");
  });
  await essai("texte sélectionné gardé pendant une mise à jour du bloc", async () => {
    await p.goto(base + "/alerts");
    const garde = await p.evaluate(async () => {
      const z = document.querySelector("main [data-rafraichir]");
      z.firstElementChild.temoin = true;
      const vrai = window.fetch;
      window.fetch = (u, o) => vrai(u, o).then(async (r) => String(u) === z.getAttribute("data-rafraichir") ? new Response('<p class="essai-neuf"></p>' + await r.text(), { status: 200 }) : r);
      const l = z.querySelector("a[href]");
      getSelection().selectAllChildren(l);
      document.dispatchEvent(new Event("mirador:rafraichir"));
      await new Promise((ok) => setTimeout(ok, 2500));
      return !getSelection().isCollapsed && z.firstElementChild.temoin === true;
    });
    if (!garde) { throw new Error("sélection perdue"); }
    await p.evaluate(() => getSelection().removeAllRanges());
    await p.waitForSelector(".essai-neuf", { state: "attached", timeout: 8000 });
  });
  await essai("recherche pas effacée par une relecture lente", async () => {
    await p.goto(base + "/probes");
    let partie, lacher;
    const enRoute = new Promise((ok) => { partie = ok; }), attendre = new Promise((ok) => { lacher = ok; });
    enFond = async (x) => { const rep = await x.fetch(); partie(); await attendre; await x.fulfill({ response: rep }); };
    await p.evaluate(() => window.annoncer("sondes"));
    await enRoute;
    await p.fill("input[data-envoi-frappe]", "zzz-rien");
    await p.waitForFunction(() => /[?&]q=zzz-rien/.test(location.search));
    lacher();
    await p.waitForTimeout(700);
    const lignes = await p.locator("#sondes-liste button[data-code]").count();
    if (lignes) { throw new Error(`${lignes} boutons de sondes revenus : la recherche est effacée`); }
  });
  // Préchargement : aucun lien d'un bloc qui se remplace. Le navigateur garde
  // en mémoire tout lien suivi, même retiré de la page (SPEC § 625).
  await essai("liens des blocs en direct pas préchargés", async () => {
    for (const u of ["/alerts", "/blocked-flows", "/web-traffic/requests"]) {
      const rep = await p.goto(base + u), regles = (rep.headers()["speculation-rules"] || "").replace(/"/g, "");
      const n = await p.evaluate(async (r) => {
        const choix = (await (await fetch(r)).json()).prefetch[0].where.selector_matches;
        return [document.querySelectorAll(choix).length, document.querySelectorAll(`:is([data-vivant], [data-rafraichir], [data-flux-fil], [data-rq-lignes]) :is(${choix})`).length];
      }, regles);
      if (!n[0] || n[1]) { throw new Error(`${u} : ${n[0]} liens suivis, dont ${n[1]} dans un bloc en direct`); }
    }
  });
  // Écran mural après une mise à jour du serveur : rechargé une fois avec son
  // nouveau style, pas en boucle si l'adresse change sans cesse.
  await essai("écran mural rechargé après une mise à jour", async () => {
    let version = 0, pages = 0;
    await p.route((u) => u.pathname === "/wall", async (x) => {
      if (x.request().isNavigationRequest()) { pages++; }
      const rep = await x.fetch();
      await x.fulfill({ response: rep, body: (await rep.text()).replace(/mirador\.css\?v=/, () => `mirador.css?essai=${version++}&v=`) });
    });
    await p.goto(base + "/wall");
    await p.evaluate(() => { sessionStorage.clear(); window.memePage = true; });
    await Promise.all([p.waitForEvent("load"), p.evaluate(() => window.annoncer("alertes"))]);
    await p.waitForFunction(() => !window.memePage);
    await p.evaluate(() => { window.memePage = true; window.annoncer("alertes"); });
    await p.waitForTimeout(3000);
    if (pages !== 2 || !await p.evaluate(() => window.memePage)) { throw new Error(`${pages} chargements de la page`); }
    await p.evaluate(() => sessionStorage.clear());
    await p.unroute((u) => u.pathname === "/wall").catch(() => {});
  });
  await contexte.close();
}

// connexionUnique : le fournisseur est un autre site ; au retour, le navigateur
// n'envoie pas le cookie de Mirador (SameSite=Strict), et la page de connexion
// revenait (SPEC § 625).
async function connexionUnique(nav, navigateur, etat, base, secret) {
  const lecture = { sub: "essai-lecture", preferred_username: "sso-lecture" };
  for (const [cas, page, qui, arrivee] of [
    ["lecture", true, lecture, "/"],
    ["lecture, renvoi aussitôt", false, lecture, "/"],
    ["administrateur", true, { sub: "essai-admin", preferred_username: "sso-admin", groups: ["admins"] }, "/login/2fa-setup"],
    ["lier son compte", true, { sub: "essai-lier", preferred_username: "admin" }, "/account"]]) {
    const ou = `connexion unique, ${cas}`, lier = arrivee === "/account";
    const contexte = await navigateur.newContext({ storageState: lier ? etat : undefined, ignoreHTTPSErrors: true, locale: "fr-FR" });
    const p = await contexte.newPage();
    p.setDefaultTimeout(15000);
    Object.assign(sso, { qui, page });
    try {
      await p.goto(base + (lier ? "/account" : "/login"));
      if (lier) {
        // Les deux gestes de la page, refaits ici : le premier navigateur a déjà
        // lié ce compte, le bouton n'y est plus pour le second.
        await p.evaluate(() => {
          const f = document.createElement("form");
          f.method = "post"; f.action = "/account/oidc"; f.id = "essai-lier";
          f.append(document.querySelector("main input[name=csrf]").cloneNode(), Object.assign(document.createElement("input"), { name: "code" }), document.createElement("button"));
          document.querySelector("main").prepend(f);
        });
        await codeSuivant(p, "#essai-lier [name=code]", secret);
        await Promise.all([p.waitForEvent("load"), p.click("#essai-lier button")]);
        await p.evaluate(() => { location.href = "/account/oidc"; });
      } else { await p.click('a[href^="/login/oidc"]'); }
      if (page) { await p.click("#ok"); }
      await p.waitForURL((u) => u.origin === base && u.pathname === arrivee);
      if (lier) { await p.waitForSelector("main > .message >> text=Compte lié"); }
      console.log(`${nav} ${ou} : bon`);
    } catch (e) { defaut(nav, ou, `${e.message.slice(0, 500)}\n  page : ${p.url().split("?")[0]}`); }
    await contexte.close();
  }
}

// notificationTouchee : sw.js avec de fausses fenêtres (un navigateur piloté ne
// peut pas toucher une notification). Rend ce qu'il a fait.
async function notificationTouchee(code, lien, adresses) {
  const fait = [], suite = {};
  const fenetres = adresses.map((a) => ({ url: "https://mirador.example.org" + a, focus: async () => { fait.push("montre " + a); }, navigate: async (l) => { fait.push(`remplace ${a} par ${l}`); return null; } }));
  const self = { addEventListener: (n, f) => { suite[n] = f; }, clients: { matchAll: async () => fenetres, openWindow: async (l) => { fait.push("ouvre " + l); } } };
  vm.runInNewContext(code, { self, URL });
  let fin;
  suite.notificationclick({ notification: { close() {}, data: { lien } }, waitUntil: (x) => { fin = x; } });
  await fin;
  return fait.join();
}

(async () => {
  if (captures) { fs.mkdirSync(captures, { recursive: true }); }
  const secret = await attendreDemo(), serveur = await ouvrirHTTPS();
  const base = "https://127.0.0.1:" + serveur.address().port;
  const ouverts = [], idp = fournisseur ? await fauxFournisseur() : null;
  // Notification touchée : la fenêtre déjà sur cette page, sinon une nouvelle ;
  // jamais l'écran mural ni une page ouverte ailleurs (SPEC § 625).
  const sw = await (await fetch(`http://${adresse}/sw.js`)).text();
  for (const [fenetres, attendu] of [[["/wall", "/rules", "/alerts/12"], "montre /alerts/12"], [["/wall", "/rules/3/edit"], "ouvre /alerts/12"], [[], "ouvre /alerts/12"]]) {
    const fait = await notificationTouchee(sw, "/alerts/12", fenetres);
    if (fait !== attendu) { defaut("sw.js", fenetres.join(" "), `${fait} au lieu de ${attendu}`); }
  }
  for (const nav of navigateurs) { // l'un après l'autre : un code 2FA chacun
    const navigateur = await playwright[nav].launch();
    const contexte = await navigateur.newContext({ ignoreHTTPSErrors: true, locale: "fr-FR" });
    await connecter(contexte, base, secret);
    const p = await contexte.newPage();
    const alerte = await numero(p, base, "/alerts", "^/alerts/\\d+$"), incident = await numero(p, base, "/incidents", "^/incidents/\\d+$");
    if (!alerte || !incident) { throw new Error(`${nav} : ni alerte ni incident dans la démonstration`); }
    ouverts.push({ nav, navigateur, alerte, incident, etat: await contexte.storageState() });
    console.log(`${nav} ${navigateur.version()} : connecté`);
  }
  // Liens et accessibilité (SPEC § 561) : une fois, avant les autres pages.
  const o1 = ouverts[0], toutes = [...PAGES, o1.alerte, o1.incident];
  const cx = await o1.navigateur.newContext({ storageState: o1.etat, ignoreHTTPSErrors: true, bypassCSP: true, locale: "fr-FR", viewport: { width: 1400, height: 900 } });
  await controles.liens(cx, base, toutes, (u, quoi) => defaut("lien", u, quoi));
  await controles.accessibilite(cx, base, toutes, (u, quoi) => defaut(o1.nav, u, quoi));
  await cx.close();
  // Gestes : un navigateur après l'autre, ils changent la même alerte et le même compte.
  for (const o of ouverts) { await gestes(o.nav, o.navigateur, o.etat, base, o.alerte); }
  if (idp) {
    for (const o of ouverts) { await connexionUnique(o.nav, o.navigateur, o.etat, base, secret); }
    idp.closeAllConnections();
    idp.close();
  }
  await Promise.all(ouverts.map(async (o) => {
    const pages = [...PAGES, o.alerte, o.incident];
    await Promise.all(LARGEURS.map((l) => passerLesPages(o.nav, o.navigateur, o.etat, base, l, pages)));
    await o.navigateur.close();
  }));
  // Même page : à peu près la même hauteur, à la police des logs près (celle du
  // système). Un écart se regarde à l'œil, il ne fait pas échouer l'essai.
  for (const [ou, h] of Object.entries(hauteurs)) {
    const l = Object.values(h), haut = Math.max(...l);
    if (haut > Math.min(...l) * 1.1) { console.log(`à regarder, ${ou} : ${Object.entries(h).map(([n, v]) => `${n} ${v} px`).join(", ")} de haut`); }
  }
  for (const x of sessions) { x.destroy(); }
  serveur.close();
  console.log(defauts.length ? `${defauts.length} défaut(s)` : `${navigateurs.join(" et ")} : ${PAGES.length + 2} pages en ${LARGEURS.join(", ")} px, rien à signaler`);
  process.exitCode = defauts.length ? 1 : 0;
})().catch((e) => { console.error(e); process.exit(1); });

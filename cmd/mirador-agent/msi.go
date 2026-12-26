// SPDX-License-Identifier: GPL-3.0-or-later

package main

// Installation par le paquet MSI Windows (SPEC § 170) : déploiement en masse
// par GPO, Intune ou tout outil qui lance « msiexec ».
//
// Le MSI copie mirador-agent.exe puis le lance, en SYSTEM, avec :
//
//	mirador-agent.exe -msi -serveur "[SERVEUR]" -jeton "[JETON]" -nom "[NOM]" …
//
// Propriétés vides (GPO : pas de propriété sur la ligne de commande) : elles
// sont lues dans « mirador-deploiement.conf », posé à côté du MSI (même
// partage). Aucune propriété et une configuration déjà en place (mise à
// jour du MSI, réparation) : la configuration est gardée telle quelle.
//
// Ce que fait cette action, comme le script PowerShell : dossiers et droits,
// service, agent.conf, jeton d'enrôlement, vérification, démarrage. Action
// locale lancée par l'installateur, jamais par le serveur.

import (
	"bufio"
	"bytes"
	"crypto/sha1" // #nosec G505 -- calcul imposé par Windows (sidService)
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"mirador-stack/internal/agent/config"
)

// FichierDeploiement : réglages posés à côté du MSI (GPO).
const FichierDeploiement = "mirador-deploiement.conf"

// Formats (les mêmes que le script PowerShell et le serveur).
var (
	formatServeur  = regexp.MustCompile(`^https://[A-Za-z0-9.-]+(:[0-9]{1,5})?(/[A-Za-z0-9._~/-]*)?$`)
	formatJeton    = regexp.MustCompile(`^[A-Za-z0-9_-]{20,256}$`)
	formatCle      = regexp.MustCompile(`^MIRADOR_[A-Z0-9_]+$`)
	formatNomLocal = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)
)

// parametresMSI : propriétés du MSI (vides si absentes).
type parametresMSI struct {
	Serveur, Jeton, Nom, Site, Env, CA string
	Proxy                              string // proxy sortant (SPEC § 174)
	SansLogs, SansMetriques            string // « 1 » : oui ; « 0 » ou « non » : non ; vide : choix en place
	Source                             string // chemin du MSI (OriginalDatabase)
}

// sidService : identifiant du compte virtuel « NT SERVICE\nom ». Windows le
// calcule d'après le nom (SHA-1 du nom en majuscules, UTF-16) : connu même si
// le service n'existe pas encore, ou plus (agent retiré, données gardées).
func sidService(nom string) string {
	var brut []byte
	for _, c := range utf16.Encode([]rune(strings.ToUpper(nom))) {
		brut = binary.LittleEndian.AppendUint16(brut, c)
	}
	h := sha1.Sum(brut) // #nosec G401 -- calcul imposé par Windows, pas une protection
	sid := "S-1-5-80"
	for i := 0; i < len(h); i += 4 {
		sid += "-" + strconv.FormatUint(uint64(binary.LittleEndian.Uint32(h[i:])), 10)
	}
	return sid
}

// planMSI : ce qu'il faut écrire (calculé et vérifié avant de toucher à quoi que ce soit).
type planMSI struct {
	garder bool   // configuration en place gardée telle quelle
	conf   string // contenu d'agent.conf
	jeton  string // jeton à écrire (vide : token déjà présent)
	ca     []byte // autorité à copier dans ca.pem (nil : rien à copier)
}

// lancerMSI : « mirador-agent.exe -msi … » (voir l'en-tête du fichier).
func lancerMSI(args []string, sortie, erreurs io.Writer) int {
	fs := flag.NewFlagSet("mirador-agent -msi", flag.ContinueOnError)
	fs.SetOutput(erreurs)
	var p parametresMSI
	fs.StringVar(&p.Serveur, "serveur", "", "adresse https:// de mirador-server")
	fs.StringVar(&p.Jeton, "jeton", "", "jeton d'enrôlement (ou de déploiement)")
	fs.StringVar(&p.Nom, "nom", "", "nom de la machine (défaut : nom de l'ordinateur)")
	fs.StringVar(&p.Site, "site", "", "site proposé")
	fs.StringVar(&p.Env, "env", "", "type proposé")
	fs.StringVar(&p.CA, "ca", "", "fichier PEM d'une autorité interne")
	fs.StringVar(&p.Proxy, "proxy", "", "proxy sortant (http://hôte:port, ou « direct »)")
	fs.StringVar(&p.SansLogs, "sans-logs", "", "1 : pas d'envoi des journaux ; 0 : les envoyer (défaut : choix en place)")
	fs.StringVar(&p.SansMetriques, "sans-metriques", "", "1 : pas d'envoi des métriques ; 0 : les envoyer (défaut : choix en place)")
	fs.StringVar(&p.Source, "source", "", "chemin du MSI (pour lire "+FichierDeploiement+")")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	hote, _ := os.Hostname()
	// Le dossier est vérifié et fermé AVANT d'y lire quoi que ce soit (SPEC
	// § 435) : sinon les réglages d'un agent.conf posé d'avance par un simple
	// utilisateur étaient repris dans la nouvelle configuration.
	var plan planMSI
	err := fermerDossiers()
	if err == nil {
		plan, err = preparerMSI(p, config.DossierConfig, config.DossierEtat, hote)
	}
	if err == nil {
		err = installerDepuisMSI(plan)
	}
	// Windows Installer ne montre pas la sortie de l'action : le résultat
	// est aussi écrit dans installation-msi.log (dossier de la configuration).
	resultat := "mirador-agent installé et démarré"
	if err != nil {
		resultat = "installation (MSI) : " + err.Error()
	}
	journalMSI(config.DossierConfig, resultat)
	if err != nil {
		fmt.Fprintln(erreurs, resultat)
		return 1
	}
	fmt.Fprintln(sortie, resultat)
	return 0
}

// journalMSI : ajoute une ligne datée à installation-msi.log (64 Kio au
// plus : recommencé au-delà). Erreurs ignorées (journal d'appoint).
func journalMSI(dossier, ligne string) {
	// Jamais de création du dossier ici (revue du 09/12) : créé avant
	// poserDroits, il aurait gardé les droits de C:\ProgramData (tout
	// utilisateur peut y écrire). Dossier absent : journal dans le dossier
	// temporaire du système.
	if _, err := os.Stat(dossier); err != nil {
		dossier = os.TempDir()
	}
	chemin := filepath.Join(dossier, "installation-msi.log")
	if info, err := os.Stat(chemin); err == nil && info.Size() > 64<<10 {
		_ = os.Remove(chemin)
	}
	f, err := os.OpenFile(chemin, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640) // #nosec G302 G304 -- chemin fixe ; lisible par le compte du service
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().Format(time.RFC3339), ligne)
}

// preparerMSI : réglages complétés, vérifiés, et contenu des fichiers.
func preparerMSI(p parametresMSI, dossierConfig, dossierEtat, hote string) (planMSI, error) {
	var plan planMSI
	confAgent := filepath.Join(dossierConfig, "agent.conf")
	enPlace := lireCles(confAgent)
	dossierSource := ""
	if p.Source != "" {
		dossierSource = filepath.Dir(p.Source)
	}
	// GPO : pas de propriété, réglages à côté du MSI.
	if p.Serveur == "" && dossierSource != "" {
		if d := lireCles(filepath.Join(dossierSource, FichierDeploiement)); len(d) > 0 {
			completer(&p.Serveur, d["MIRADOR_SERVEUR"])
			completer(&p.Jeton, d["MIRADOR_JETON"])
			completer(&p.Nom, d["MIRADOR_NOM"])
			completer(&p.Site, d["MIRADOR_SITE"])
			completer(&p.Env, d["MIRADOR_ENV"])
			completer(&p.CA, d["MIRADOR_CA"])
			completer(&p.Proxy, d["MIRADOR_PROXY"])
			completer(&p.SansLogs, sansDepuis(d["MIRADOR_JOURNAL"]))
			completer(&p.SansMetriques, sansDepuis(d["MIRADOR_METRIQUES"]))
		}
	}
	if p.Serveur == "" {
		if enPlace["MIRADOR_SERVEUR"] != "" {
			// Mise à jour du MSI ou réparation : rien à changer.
			plan.garder = true
			return plan, nil
		}
		return plan, errors.New("propriété SERVEUR=https://… requise (ou " + FichierDeploiement + " à côté du MSI)")
	}
	p.Serveur = strings.TrimRight(p.Serveur, "/")
	if !formatServeur.MatchString(p.Serveur) {
		return plan, errors.New("SERVEUR doit être une adresse https:// (sans espace ni paramètre)")
	}
	if p.Jeton != "" && !formatJeton.MatchString(p.Jeton) {
		return plan, errors.New("JETON mal formé")
	}
	_, errToken := os.Stat(filepath.Join(dossierEtat, "token"))
	tokenPresent := errToken == nil
	if p.Jeton == "" && !tokenPresent {
		return plan, errors.New("propriété JETON requise : interface, Machines › Ajouter")
	}
	if !tokenPresent {
		plan.jeton = p.Jeton
	}
	completer(&p.Nom, enPlace["MIRADOR_NOM"])
	completer(&p.Nom, strings.ToLower(hote))
	if !formatNomLocal.MatchString(p.Nom) {
		return plan, fmt.Errorf("nom de machine invalide : %q (propriété NOM pour le choisir)", p.Nom)
	}
	completer(&p.Site, enPlace["MIRADOR_SITE"])
	completer(&p.Env, enPlace["MIRADOR_ENV"])
	for _, e := range []string{p.Site, p.Env} {
		if e != "" && !formatNomLocal.MatchString(e) {
			return plan, fmt.Errorf("étiquette invalide : %q", e)
		}
	}
	// Proxy sortant : gardé d'une installation à l'autre ; même forme que
	// celle acceptée par l'agent (jamais écrit dans le journal du MSI).
	completer(&p.Proxy, enPlace["MIRADOR_PROXY"])
	if _, _, err := config.LireProxy(p.Proxy); err != nil {
		return plan, errors.New("PROXY : http://hôte:port (ou https://, socks5://), ou « direct »")
	}
	caEnPlace := filepath.Join(dossierConfig, "ca.pem")
	switch {
	case p.CA != "":
		// Chemin relatif : à côté du MSI (partage de la GPO).
		if !filepath.IsAbs(p.CA) && dossierSource != "" {
			p.CA = filepath.Join(dossierSource, p.CA)
		}
		brut, err := os.ReadFile(p.CA) // #nosec G304 -- fichier choisi par l'administrateur qui déploie
		if err != nil || len(brut) > 1<<20 || !bytes.Contains(brut, []byte("-----BEGIN CERTIFICATE-----")) {
			return plan, fmt.Errorf("CA : %s n'est pas un fichier PEM lisible", p.CA)
		}
		plan.ca = brut
	case enPlace["MIRADOR_CA"] != "":
		// Gardée d'une installation à l'autre.
	default:
		caEnPlace = ""
	}

	var b strings.Builder
	b.WriteString("# agent.conf - généré par le paquet MSI de mirador-agent (mode mirador-server)\n")
	b.WriteString("# Format CLE=valeur. Une clé inconnue empêche le démarrage (sécurité).\n")
	b.WriteString("# Le token est dans donnees\\token, jamais ici. Les autres réglages viennent\n")
	b.WriteString("# de l'interface de mirador (configuration distante).\n\n")
	fmt.Fprintf(&b, "MIRADOR_NOM=%s\n", p.Nom)
	if p.Site != "" {
		fmt.Fprintf(&b, "MIRADOR_SITE=%s\n", p.Site)
	}
	if p.Env != "" {
		fmt.Fprintf(&b, "MIRADOR_ENV=%s\n", p.Env)
	}
	fmt.Fprintf(&b, "MIRADOR_SERVEUR=%s\n", p.Serveur)
	if caEnPlace != "" {
		fmt.Fprintf(&b, "MIRADOR_CA=%s\n", caEnPlace)
	}
	if p.Proxy != "" {
		fmt.Fprintf(&b, "MIRADOR_PROXY=%s\n", p.Proxy)
	}
	completer(&p.SansMetriques, sansDepuis(enPlace["MIRADOR_METRIQUES"]))
	completer(&p.SansLogs, sansDepuis(enPlace["MIRADOR_JOURNAL"]))
	fmt.Fprintf(&b, "MIRADOR_METRIQUES=%s\n", ouiNon(!demande(p.SansMetriques)))
	fmt.Fprintf(&b, "MIRADOR_JOURNAL=%s\n", ouiNon(!demande(p.SansLogs)))
	plan.conf = b.String()
	if repris := reglagesRepris(plan.conf, enPlace); repris != "" {
		plan.conf += "\n# Réglages posés à la main, repris de la configuration précédente.\n" + repris
	}
	return plan, nil
}

// sansDepuis : MIRADOR_JOURNAL ou MIRADOR_METRIQUES (oui, non) → propriété
// SANSLOGS ou SANSMETRIQUES (0, 1 ; vide : rien de choisi).
func sansDepuis(valeur string) string {
	switch strings.Trim(valeur, `"'`) {
	case "non":
		return "1"
	case "oui":
		return "0"
	}
	return ""
}

// demande : propriété SANSLOGS ou SANSMETRIQUES posée (« 0 », « non » : non).
func demande(v string) bool {
	return v != "" && v != "0" && !strings.EqualFold(v, "non")
}

// reglagesRepris : réglages posés à la main dans agent.conf (MIRADOR_CHECKS=non…)
// et que le MSI n'écrit pas : gardés quand il est relancé avec ses propriétés
// (GPO), comme le font les scripts d'installation. Jamais un token ni un
// jeton, ni une clé gérée ici par une propriété, ni une clé inconnue de cette
// version (elle empêcherait le démarrage).
func reglagesRepris(conf string, enPlace map[string]string) string {
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(enPlace)) {
		if !formatCle.MatchString(k) || strings.Contains(k, "TOKEN") || strings.Contains(k, "JETON") ||
			slices.Contains([]string{"MIRADOR_SITE", "MIRADOR_ENV", "MIRADOR_CA", "MIRADOR_PROXY", "MIRADOR_URL_METRIQUES", "MIRADOR_URL_LOGS"}, k) ||
			strings.Contains(conf, "\n"+k+"=") {
			continue
		}
		ligne := k + "=" + enPlace[k] + "\n"
		if _, err := config.Lire(strings.NewReader(ligne)); err != nil && strings.Contains(err.Error(), "clé inconnue") {
			continue
		}
		b.WriteString(ligne)
	}
	return b.String()
}

// ecrire : agent.conf, ca.pem et jeton (après la création des dossiers et de
// leurs droits : les fichiers en héritent).
func (plan planMSI) ecrire(dossierConfig, dossierEtat string) error {
	if plan.garder {
		return nil
	}
	if err := os.MkdirAll(dossierEtat, 0o750); err != nil {
		return err
	}
	if plan.ca != nil {
		if err := os.WriteFile(filepath.Join(dossierConfig, "ca.pem"), plan.ca, 0o644); err != nil { // #nosec G306 -- certificat public
			return err
		}
	}
	// Droits réels sous Windows : ceux du dossier (SDDL posée par -service
	// installer) ; 0640 comme sous Linux (le service lit, ne change pas).
	if err := os.WriteFile(filepath.Join(dossierConfig, "agent.conf"), []byte(plan.conf), 0o640); err != nil { // #nosec G306 -- lu par le compte du service ; mot de passe du proxy possible (dossier fermé, SDDL)
		return err
	}
	if plan.jeton != "" {
		if err := os.WriteFile(filepath.Join(dossierEtat, "jeton"), []byte(plan.jeton+"\n"), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// lireCles : clés CLE=valeur d'un fichier (absent ou illisible : vide).
func lireCles(chemin string) map[string]string {
	fd, err := os.Open(chemin) // #nosec G304 -- fichiers de l'agent ou posés à côté du MSI
	if err != nil {
		return nil
	}
	defer fd.Close()
	cles := map[string]string{}
	sc := bufio.NewScanner(io.LimitReader(fd, 64<<10))
	for sc.Scan() {
		ligne := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\uFEFF")) // Bloc-notes : BOM possible
		if ligne == "" || strings.HasPrefix(ligne, "#") {
			continue
		}
		if k, v, ok := strings.Cut(ligne, "="); ok {
			cles[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return cles
}

func completer(v *string, defaut string) {
	if *v == "" {
		*v = defaut
	}
}

func ouiNon(b bool) string {
	if b {
		return "oui"
	}
	return "non"
}

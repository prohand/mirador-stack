// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"html/template"
	"io"
	"io/fs"
	"math"
	"mime"
	"mirador-stack/internal/durees"
	"mirador-stack/internal/heure"
	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/taches"
	"net/http"
	"net/netip"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

//go:embed gabarits statique
var fichiers embed.FS

// --- Fichiers statiques ------------------------------------------------------------
//
// Embarqués dans le binaire, compressés une fois au démarrage (gzip), servis
// avec une empreinte dans l'adresse (?v=…) : le navigateur les garde un an
// et ne les redemande jamais tant que le binaire ne change pas.

type statique struct {
	brut, gz   []byte
	type_, ver string
}

var statiques = map[string]*statique{}

func init() {
	_ = fs.WalkDir(fichiers, "statique", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		// Parties de mirador.js : servies seulement recollées (voir scriptMirador).
		if strings.HasPrefix(p, dossierPartiesJS+"/") {
			return nil
		}
		b, err := fichiers.ReadFile(p)
		if err != nil {
			return err
		}
		// Fichiers servis sous /static/ (liens en anglais, 08/12) ; le dossier
		// embarqué garde son nom « statique ».
		nom := strings.TrimPrefix(p, "statique/")
		ajouterStatique(nom, alleger(nom, b))
		return nil
	})
	ajouterStatique("mirador.js", alleger("mirador.js", scriptMirador()))
	// Textes des scripts en anglais (SPEC § 159), tirés du catalogue.
	ajouterStatique("i18n-en.js", i18n.ScriptJS())
	manifesteAnglais()
	versionnerFeuilles()
}

// dossierPartiesJS : les parties de mirador.js, une par sujet (SPEC § 213).
const dossierPartiesJS = "statique/js"

// scriptMirador : mirador.js recollé à partir de ses parties
// (statique/js/NN-name.js), dans l'ordre de leur numéro. SPEC § 213 : un
// seul fichier de 3 700 lignes devenait dur à relire ; le découpage ne
// change rien pour le navigateur (une seule requête, même script, même
// ordre d'exécution). Fait une fois au démarrage (~0,2 Mio gardés).
// Une partie illisible est une faute de construction : arrêt net (les
// fichiers sont embarqués dans le binaire, testés par la CI).
func scriptMirador() []byte {
	es, err := fs.ReadDir(fichiers, dossierPartiesJS)
	if err != nil {
		panic("mirador.js : " + err.Error())
	}
	var b bytes.Buffer
	for _, e := range es { // ReadDir rend les noms triés : 01-…, 02-…
		if e.IsDir() || path.Ext(e.Name()) != ".js" {
			continue
		}
		c, err := fs.ReadFile(fichiers, dossierPartiesJS+"/"+e.Name())
		if err != nil {
			panic("mirador.js : " + err.Error())
		}
		b.Write(c)
	}
	return b.Bytes()
}

// manifesteAnglais : manifeste de l'application installée en anglais
// (description et noms des raccourcis), tiré une fois au démarrage du
// manifeste français et du catalogue de traductions. SPEC § 182 (revue de
// l'interface, A12) : avant, les raccourcis restaient en français
// (« Santé de mirador ») pour un compte en anglais.
func manifesteAnglais() {
	s := statiques["/static/mirador.webmanifest"]
	if s == nil {
		return
	}
	var m map[string]any
	if json.Unmarshal(s.brut, &m) != nil {
		return
	}
	traduire := func(o map[string]any, cles ...string) {
		for _, k := range cles {
			if v, ok := o[k].(string); ok {
				o[k] = i18n.Message(i18n.EN, v)
			}
		}
	}
	m["lang"] = "en"
	traduire(m, "description")
	if rs, ok := m["shortcuts"].([]any); ok {
		for _, r := range rs {
			if o, ok := r.(map[string]any); ok {
				traduire(o, "name", "short_name")
			}
		}
	}
	if b, err := json.MarshalIndent(m, "", "  "); err == nil {
		ajouterStatique("mirador.en.webmanifest", b)
	}
}

// adresseManifeste : manifeste dans la langue de la page. Sans « ?v= » :
// le navigateur le relit lui-même (ETag), son adresse doit rester stable.
func adresseManifeste(l i18n.Langue) string {
	if l == i18n.EN {
		return "/static/mirador.en.webmanifest"
	}
	return "/static/mirador.webmanifest"
}

// reUrlStatique : adresses « url(/static/…) » d'une feuille de style.
var reUrlStatique = regexp.MustCompile(`url\("?(/static/[^")?]+)"?\)`)

// versionnerFeuilles : dans les feuilles de style servies, les adresses
// des polices reçoivent leur empreinte (« ?v=… »), comme les liens des
// gabarits. SPEC § 182 (revue de l'interface du 10/12) : sans elle, les
// polices étaient revalidées (4 réponses « 304 ») à chaque page. Le
// fichier d'origine ne change pas : la réécriture est faite une fois, au
// démarrage.
func versionnerFeuilles() {
	for nom, s := range statiques {
		if !strings.HasPrefix(s.type_, "text/css") {
			continue
		}
		neuf := reUrlStatique.ReplaceAllFunc(s.brut, func(m []byte) []byte {
			adr := string(reUrlStatique.FindSubmatch(m)[1])
			if x := statiques[adr]; x != nil {
				return []byte(`url("` + adr + "?v=" + x.ver + `")`)
			}
			return m
		})
		if !bytes.Equal(neuf, s.brut) {
			ajouterStatique(strings.TrimPrefix(nom, "/static/"), neuf)
		}
	}
}

// ajouterStatique : fichier servi sous /static/<nom>, compressé une fois.
func ajouterStatique(nom string, b []byte) {
	var gz bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&gz, gzip.BestCompression)
	_, _ = zw.Write(b)
	_ = zw.Close()
	e := sha256.Sum256(b)
	t := mime.TypeByExtension(path.Ext(nom))
	switch path.Ext(nom) {
	case ".woff2":
		t = "font/woff2"
	case ".webmanifest": // manifeste de l'application installée (PWA)
		t = "application/manifest+json"
	case ".ico":
		t = "image/x-icon"
	}
	if nom == fichierPrecharge {
		t = "application/speculationrules+json" // type exigé par le navigateur
	}
	if t == "" {
		t = "application/octet-stream"
	}
	statiques["/static/"+nom] = &statique{brut: b, gz: gz.Bytes(), type_: t, ver: hex.EncodeToString(e[:6])}
}

// adresseStatique : chemin avec l'empreinte du contenu.
func adresseStatique(nom string) string {
	if s := statiques["/static/"+nom]; s != nil {
		return "/static/" + nom + "?v=" + s.ver
	}
	return "/static/" + nom
}

func servirStatique(w http.ResponseWriter, r *http.Request) {
	s := statiques[r.URL.Path]
	if s == nil || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", s.type_)
	// Durée de garde posée AVANT la réponse « 304 » (SPEC § 182, revue de
	// l'interface du 10/12) : sinon le « no-store » de toute l'interface
	// partait avec le 304 et le navigateur l'appliquait au fichier gardé.
	h.Set("Cache-Control", cacheStatique(r.URL.Query().Get("v"), s.ver))
	h.Set("Vary", "Accept-Encoding")
	// Empreinte du contenu : un navigateur qui l'a déjà reçoit « 304 »
	// (manifeste et adresses sans « ?v= »).
	etag := `"` + s.ver + `"`
	h.Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	corps := s.brut
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") && len(s.gz) < len(s.brut) {
		h.Set("Content-Encoding", "gzip")
		corps = s.gz
	}
	h.Set("Content-Length", fmt.Sprint(len(corps)))
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(corps)
}

// cacheStatique : en-tête Cache-Control d'un fichier statique demandé avec
// l'empreinte v (vide : sans « ?v= »). Empreinte actuelle : gardé un an
// sans redemander (l'adresse change avec le contenu) ; sans empreinte ou
// empreinte périmée (page restée ouverte pendant une mise à jour) :
// revalidé à chaque fois.
func cacheStatique(v, ver string) string {
	if v != "" && v == ver {
		return "public, max-age=31536000, immutable"
	}
	return "no-cache"
}

// --- Gabarits ----------------------------------------------------------------------

// gabarits : pages d'une langue. Au démarrage, seul le plan est lu (où est
// chaque morceau) ; une page est préparée à sa première ouverture, avec les
// morceaux dont elle se sert (SPEC § 523).
type gabarits struct {
	l    i18n.Langue        // langue de ces gabarits (SPEC § 159)
	plan map[string]morceau // nom défini → où le lire
	noms map[string]source  // page → ses fichiers

	mu    sync.Mutex
	prets map[string]*pagePrete
	tour  uint64
}

type morceau struct {
	fichier    string
	debut, fin int
}

type source struct{ cadre, fichier string }

type pagePrete struct {
	t   *template.Template
	vue uint64 // dernière demande (gabarits.tour)
}

// maxPagesPretes : par langue, environ 7 Mio. Au-delà, la page demandée il y
// a le plus longtemps est oubliée ; elle sera relue (2 ms).
const maxPagesPretes = 24

// fuseau : fuseau d'affichage des dates (réglage « Interface »).
var fuseau atomic.Pointer[time.Location]

// Fuseau : fuseau horaire de l'interface (heures montrées, heure de la
// journée des habitudes, SPEC § 190).
func Fuseau() *time.Location { return fuseau.Load() }

func init() {
	if l, err := time.LoadLocation(heure.FuseauDefaut()); err == nil {
		fuseau.Store(l)
	} else {
		fuseau.Store(time.UTC)
	}
	taches.Fuseau = Fuseau // échéances des tâches quotidiennes
}

func fonctionsFR() template.FuncMap {
	return template.FuncMap{
		"statique":  adresseStatique,
		"manifeste": func() string { return adresseManifeste(i18n.FR) },
		// marqueScripts : place des scripts facultatifs (voir scriptsFacultatifs).
		"commandes":     commandes,
		"marqueLecture": func() template.HTML { return template.HTML(marqueLecture) }, // #nosec G203 -- texte fixe du code
		"marqueScripts": func() template.HTML { return template.HTML(marqueScripts) }, // #nosec G203 -- texte fixe du code
		// familleIP : « IPv4 » ou « IPv6 » (SPEC § 154), affiché à côté d'une
		// adresse pour éviter de prendre une IPv6 dont la fin ressemble à une
		// IPv4 (ex. « …:198:51:100:7 ») pour une IPv4 mal écrite.
		"familleIP": familleIP,
		// dateS / dateMs : horodatage Unix (secondes / millisecondes) → texte.
		"dateS": func(s int64) string {
			if s <= 0 {
				return "—"
			}
			return time.Unix(s, 0).In(fuseau.Load()).Format(formatDate)
		},
		// heureLog : « 23:52 » aujourd'hui, sinon « 14/11 23:52 » (page Logs).
		// coupeURL : adresse avec des points de coupure (<wbr>) après « / », « . »,
		// « ? », « & » : sur téléphone, une longue adresse passe à la ligne à
		// ces endroits plutôt qu'au milieu d'un mot (retour du 20/11).
		// coupeOuFiche : pareil, sauf si elle contient une adresse IP publique,
		// alors en lien vers sa fiche.
		"coupeURL":     coupeURL,
		"coupeOuFiche": coupeOuFiche,
		"choixDuree":   choixDuree,
		// moisAnnee : « novembre 2026 » (version de la base GéoIP).
		"moisAnnee": moisAnnee,
		// heure : « aujourd'hui 03:43 », « demain 03:43 » ou date (fuseau de l'interface).
		// lienMachine : fiche d'une machine ; « mirador-server » (sondes et
		// alertes du serveur lui-même) n'a pas de fiche : page Santé.
		"lienMachine": lienMachine,
		// Noms en lien vers leur fiche, si elle existe (SPEC § 563).
		"nomMachine":      nomMachine,
		"motsMachines":    motsMachines,
		"lienConteneur":   lienConteneur,
		"nomDomaine":      nomDomaine,
		"valeurEtiquette": valeurEtiquette,
		"lienBilan":       lienBilan,           // SPEC § 513
		"noteRegle":       alertes.NoteLisible, // sans renvoi interne (SPEC § 535)
		"nbControles":     func() int { return len(catalogueBilan) },
		"premiers":        func(l []string, n int) []string { return l[:min(len(l), n)] },
		"heure": func(t time.Time) string {
			loc := fuseau.Load()
			l, n := t.In(loc), time.Now().In(loc)
			switch {
			case l.YearDay() == n.YearDay() && l.Year() == n.Year():
				return "aujourd'hui " + l.Format("15:04")
			case l.Year() == n.AddDate(0, 0, 1).Year() && l.YearDay() == n.AddDate(0, 0, 1).YearDay():
				return "demain " + l.Format("15:04")
			}
			return l.Format("02/01 15:04")
		},
		// heureLocaleDe : « HH:MM » UTC → heure du fuseau de l'interface.
		"heureLocaleDe": func(utc string) string { return heureLocale(utc, fuseau.Load(), time.Now()) },
		// dureeSec : durée réglable en secondes (attributs data-* lus par mirador.js).
		"dureeSec": func(d any) int64 { return reflect.ValueOf(d).Int() / int64(time.Second) },
		"heureLog": func(ms int64) string {
			t := time.UnixMilli(ms).In(fuseau.Load())
			if t.Format("2006-01-02") == time.Now().In(fuseau.Load()).Format("2006-01-02") {
				return t.Format("15:04")
			}
			return t.Format("02/01 15:04")
		},
		"dateMs": dateMsFR,
		// fuseauNom : nom IANA du fuseau de l'interface (« Europe/Paris »),
		// posé sur <body data-fuseau> : les courbes (graphes.js) affichent
		// leurs heures dans ce fuseau, comme les tableaux et les logs, et non
		// dans celui du navigateur (SPEC § 182, revue de l'interface du 10/12).
		"fuseauNom":     func() string { return fuseau.Load().String() },
		"heureCourte":   func(t time.Time) string { return t.In(fuseau.Load()).Format("15:04") },
		"heureSecondes": func(t time.Time) string { return t.In(fuseau.Load()).Format("15:04:05") },
		// nomCourt : nom d'une sonde sans « - machine » là où la machine est
		// déjà affichée (retour du 12/12).
		"nomCourt":   nomCourtSonde,
		"dateCourte": func(t time.Time) string { return t.In(fuseau.Load()).Format("02/01") },
		"date": func(t time.Time) string {
			if t.IsZero() {
				return "—"
			}
			return t.In(fuseau.Load()).Format(formatDate)
		},
		"depuisS": func(s int64) string { return depuis(s * 1000) },
		// pageDatee : page de mesures ou d'états, qui vieillit si elle reste
		// ouverte (SPEC § 282, js/03-auto-refresh.js) ; pas les réglages.
		"pageDatee": func(menu string) bool { return pagesDatees[menu] },
		// ic / icDe : icône d'un bloc, devant son titre (SPEC § 507, icones_blocs.go).
		"ic": iconeBloc, "icDe": iconeTitre, "icPanneau": iconePanneau,
		// premiereLigne : début d'un texte libre (résumé des notes d'une
		// machine, SPEC § 248.1), 80 caractères au plus.
		"premiereLigne": premiereLigne,
		// quandS / quandMs : « il y a … » avec la date complète au survol
		// (SPEC § 227.12) ; réécrites par langue dans langue_gabarits.go.
		"quandS":  func(s int64) template.HTML { return quand(s*1000, depuis(s*1000), dateMsFR(s*1000)) },
		"quandMs": func(ms int64) template.HTML { return quand(ms, depuis(ms), dateMsFR(ms)) },
		// sansIlYA : « il y a 5 min » → « 5 min » (colonne dont le titre le dit déjà).
		"sansIlYA": func(s string) string { return strings.TrimPrefix(s, "il y a ") },
		// nomFichier : dernier morceau d'un chemin (« /etc/ssl/a/b.crt » →
		// « b.crt »), pour une tuile étroite (SPEC § 224.3) ; le chemin
		// complet reste dans l'infobulle.
		"nomFichier": nomFichier,
		// groupeModele : groupe des règles d'un modèle (même forme que
		// modeles.regle) ; la pastille « Modèle … » n'est montrée que hors
		// de ce groupe (SPEC § 268).
		"groupeModele": func(nom string) string { return "modele_" + strings.ReplaceAll(nom, "-", "_") },
		// valeur : valeur déjà mise en forme par le code (« 3 j », « 1,2 Go »),
		// écrite à l'anglaise si la page est en anglais (SPEC § 159).
		"valeur": func(s string) string { return s },
		// message : texte venu du code qui peut mêler des données (résumé
		// d'une alerte) : traduit s'il est au catalogue (modèles compris),
		// échappé comme un texte ordinaire (français inchangé).
		"message": func(s string) string { return s },
		// Adresses IP publiques en liens vers leur fiche (liens_adresses.go).
		"avecFiches":   avecFiches,
		"ficheDe":      func(v any) template.HTML { return ficheDe(i18n.FR, v) },
		"ficheMachine": func(nom string) template.HTML { return ficheMachine(i18n.FR, nom) },
		"depuisMs":     depuis,
		// joindre : « a, b, c » (liste de noms).
		"joindre":     func(l []string) string { return strings.Join(l, ", ") },
		"duree":       func(d time.Duration) string { return dureeLisible(d) },
		"dureeC":      dureeCourte,
		"enUnite":     enUnite,
		"ancre":       ancre,
		"docs":        func(chemin string) string { return AdresseDocs + chemin },
		"taille":      tailleLisible,
		"ecartTaille": ecartTaille,
		// Sauvegardes Proxmox (SPEC § 89) : taille en octets (float), durée.
		"tailleOctets": func(v float64) string { return tailleLisible(int64(v)) },
		// decimale, decimaleSigne : « 5,2 », « +1,5 » (« 5.2 » en anglais) :
		// un nombre à lire ; printf "%.1f" reste pour les places dans un dessin.
		"decimale":      func(v float64) string { return virgule(fmt.Sprintf("%.1f", v)) },
		"decimaleSigne": func(v float64) string { return virgule(fmt.Sprintf("%+.1f", v)) },
		"score":         func(v float64) string { return virgule(fmt.Sprintf("%+.2f", v)) },
		"egal":          func(a, b any) bool { return fmt.Sprint(a) == fmt.Sprint(b) },
		"sub":           func(a, b int) int { return a - b },
		"add":           func(a, b int) int { return a + b },
		"seuil":         formatSeuil,
		// barres : texte sur plusieurs lignes → une ligne (« | » entre elles).
		"barres": func(s string) string { return strings.ReplaceAll(s, "\n", " | ") },
		// dict : paramètres nommés pour un morceau de gabarit (« clé », valeur…).
		"dict": func(kv ...any) (map[string]any, error) {
			if len(kv)%2 != 0 {
				return nil, errors.New("dict : nombre d'arguments impair") // i18n:non
			}
			m := make(map[string]any, len(kv)/2)
			for i := 0; i < len(kv); i += 2 {
				k, ok := kv[i].(string)
				if !ok {
					return nil, errors.New("dict : clé non texte") // i18n:non
				}
				m[k] = kv[i+1]
			}
			return m, nil
		},
		"liste":     func(v ...string) []string { return v },
		"enMs":      func(s int64) int64 { return s * 1000 },
		"dateSec":   func(s int64) string { return time.Unix(s, 0).In(fuseau.Load()).Format("02/01/2006 15:04:05") },
		"dansListe": func(s string, l []string) bool { return slices.Contains(l, s) },
		// choixIcone : données du morceau « choix-icone » (éditeur).
		"choixIcone": func(icone, teinte string, icones, teintes []string) map[string]any {
			return map[string]any{"Icone": icone, "Teinte": teinte, "Icones": icones, "Teintes": teintes}
		},
		"scenarioCS": scenarioCS,
		// nomPays : « FR » → « France (FR) » quand le nom est connu.
		"nomPays": func(code string) string {
			if n, ok := nomsPays[code]; ok {
				return n + " (" + code + ")"
			}
			return code
		},
		// choix : données du morceau « choix-liste » (liste déroulante).
		"choix": func(nom, actuel string, valeurs []string) map[string]any {
			return map[string]any{"Nom": nom, "Actuel": actuel, "Valeurs": valeurs}
		},
		"ecart":   func(a, b time.Time) time.Duration { return b.Sub(a) },
		"drapeau": drapeau,
		"somme":   func(a, b int64) int64 { return a + b },
		"enGo": func(n int64) string {
			return strings.Replace(fmt.Sprintf("%.1f", float64(n)/(1<<30)), ".", ",", 1)
		},
		"enGoEntier": func(n int64) string { return fmt.Sprintf("%.0f", float64(n)/(1<<30)) },
		// onglet : onglets des réglages (l'onglet Olvid n'apparaît que si
		// le canal est activé).
		"onglet": func(p any, actif string) ongletsReglages {
			o := ongletsReglages{Actif: actif}
			switch v := p.(type) {
			case Page:
				o.Olvid, o.Admin = v.Olvid, v.Admin
			case *Page:
				o.Olvid, o.Admin = v.Olvid, v.Admin
			}
			return o
		},
		"ongletsReglages": ongletsReglagesDe,
		// accord : « alerte(s) » → « alerte » ou « alertes » selon le nombre.
		"accord": accorder,
		// joindreAvec : textes non vides séparés par sep (« maison · vm ») ; vide
		// si aucun (SPEC § 274 : fiche d'une machine sans site).
		"joindreAvec": func(sep string, textes ...string) string {
			return strings.Join(slices.DeleteFunc(slices.Clone(textes), func(s string) bool { return s == "" }), sep)
		},
		// masque : bloc de la vue d'ensemble caché sur ordinateur et sur
		// téléphone : pas la peine de le construire (grand parc, SPEC § 141).
		"masque": func(classes string) bool {
			return strings.Contains(classes, "cache-o") && strings.Contains(classes, "cache-t")
		},
		// nombre : entier avec espace fine entre les milliers (38 214).
		"nombre": nombreLisible,
		// Nombre à virgule montré sans elle, milliers séparés : « 6 604 » (SPEC § 596).
		"arrondi":  func(x float64) string { return nombreLisible(int(math.Round(x))) },
		"tailleDF": tailleDF,
		// sorte : « sonde http » → « Sonde HTTP », « conteneur » → « Conteneur »
		// (affichage seulement ; la valeur sert aux filtres).
		"sorte": sorteLisible,
		// nomAlerte : « MiseAJourAgentEchouee » → « Mise à jour de l'agent
		// échouée » (libelle_regle.go, SPEC § 73).
		"nomAlerte": libelleRegle,
		// Cible ou liste de règles en mots (SPEC § 566) ; langue : langue_gabarits.go.
		"cibleTexte":    func(c cibleClaire) string { return c.EnTexte(i18n.FR) },
		"reglesEnClair": func(noms []string) string { return titresRegles(i18n.FR, noms) },
		// etatAlerte : « en_attente » → « En attente », « active » → « En cours ».
		"etatAlerte": etatAlerte,
		// nomRegleDe : accepte aussi un texte traduit ({{nomRegleDe (t .Titre)}}).
		"nomRegleDe":   func(v any) string { return nomRegleDe(texteBrut(v)) },
		"partieExport": partieExport,
		"groupeRegle":  groupeRegle,
		"dureeFr":      dureeFr,
		"motTechnique": motTechnique,
		"quiLisible":   quiLisible,
		// Tâches planifiées (SPEC § 80) : valeurs des formulaires.
		"secondes": func(d time.Duration) int64 { return int64(d / time.Second) },
		"minutes":  func(d time.Duration) int64 { return int64(d / time.Minute) },
		"heures":   func(d time.Duration) string { return strconv.FormatFloat(d.Hours(), 'f', -1, 64) },
		"autrePeriode": func(d time.Duration) bool {
			return d != 0 && d != time.Hour && d != 24*time.Hour && d != 7*24*time.Hour
		},
		"tacheParDefaut": func() taches.Tache {
			return taches.Tache{Source: taches.SourcePing, Periode: 24 * time.Hour, Marge: time.Hour, Gravite: "warning"}
		},
		// nom (facultatif) : montré dans « Nom affiché » (« vide = nom
		// d'origine (…) ») du formulaire « Suivre ».
		"tacheDetecteeDefaut": func(source string, nom ...string) taches.Tache {
			t := taches.Tache{Source: source, Periode: 24 * time.Hour, Marge: 2 * time.Hour, Gravite: "warning"}
			if len(nom) > 0 {
				t.Nom = nom[0]
			}
			if source == "systemd" {
				t.Periode, t.Marge = 0, time.Hour
			}
			return t
		},
		// majuscule : accepte aussi un texte traduit ({{majuscule (t "…")}}).
		"valeurCourte": valeurCourte,
		"majuscule": func(v any) any {
			switch s := v.(type) {
			case template.HTML:
				return template.HTML(majusculeDebut(string(s))) // #nosec G203 -- texte déjà échappé par t, seule la 1re lettre change
			case string:
				if s == "" {
					return s
				}
				return majusculeDebut(s)
			}
			return v
		},
		"menu": func(href, icone, libelle, actif, cle string, compteur int) lienMenu {
			return lienMenu{Href: href, Icone: icone, Libelle: libelle, Actif: actif == cle, Compteur: compteur}
		},
		"initiale": func(nom string) string {
			for _, r := range nom {
				return string(r)
			}
			return "?"
		},
		// Colonnes que l'on peut masquer dans le tableau de la vue d'ensemble.
		"colonnesParc": func() map[string]string {
			return map[string]string{"courbe": "Courbe CPU", "cpu": "CPU", "memoire": "Mémoire", "disque": "Disque",
				"alertes": "Alertes", "valider": "À valider", "majs": "Mises à jour", "vu": "Vu",
				"site": "Site", "type": "Type"}
		},
		// colonnesParcCachees : colonnes masquées d'office (navigateur sans
		// choix enregistré) : Site et Type seulement s'il y a un seul site ou
		// un seul type dans le parc (retour du 19/11, SPEC § 71).
		"colonnesParcCachees": colonnesParcCachees,
		"entier":              func(f float64) int64 { return int64(f) },
	}
}

// depuis : « il y a 3 min ».
// dateMsFR : horodatage en millisecondes → « 16/12/2026 21:56 ».
func dateMsFR(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	return time.UnixMilli(ms).In(fuseau.Load()).Format(formatDate)
}

// formatDate : date complète affichée (SPEC § 227.12), sans secondes :
// elles ne servaient à rien sur une date de création, d'expiration ou de
// fin. Les secondes restent là où elles comptent (lignes de logs, flux en
// direct, exports CSV).
const formatDate = "02/01/2006 15:04"

// quand : « il y a 5 min » dans une balise <time> qui donne la date
// complète au survol (title) et en clair pour les outils (datetime).
// rel et complet sont déjà écrits dans la langue de la page.
func quand(ms int64, rel, complet string) template.HTML {
	if ms <= 0 {
		return template.HTML(template.HTMLEscapeString(rel)) // #nosec G203 -- texte échappé
	}
	iso := time.UnixMilli(ms).UTC().Format(time.RFC3339)
	return template.HTML(`<time datetime="` + iso + `" title="` + template.HTMLEscapeString(complet) + `">` + // #nosec G203 -- textes échappés
		template.HTMLEscapeString(rel) + `</time>`)
}

func depuis(ms int64) string {
	if ms <= 0 {
		return "jamais"
	}
	d := time.Since(time.UnixMilli(ms))
	if d < 0 {
		return "dans " + dureeLisible(-d)
	}
	if d < 5*time.Second {
		return "à l'instant" // plutôt que « il y a 0 s »
	}
	return "il y a " + dureeLisible(d)
}

// dureeLisible : durée écrite comme partout (SPEC § 286).
func dureeLisible(d time.Duration) string { return durees.Texte(d) }

// dureeCourte : durée réglable affichée simplement (« 30 min », « 12 h »,
// « 7 j », « 1 an ») ; accepte time.Duration et les types Duree.
func dureeCourte(v any) string {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Int64 {
		return fmt.Sprint(v)
	}
	d := time.Duration(rv.Int())
	an, jour := 365*24*time.Hour, 24*time.Hour
	switch {
	case d <= 0:
		return "0"
	case d%an == 0:
		if d == an {
			return "1 an"
		}
		return fmt.Sprintf("%d ans", d/an)
	case d%jour == 0:
		return fmt.Sprintf("%d j", d/jour)
	case d%time.Hour == 0:
		return fmt.Sprintf("%d h", d/time.Hour)
	case d%time.Minute == 0:
		return fmt.Sprintf("%d min", d/time.Minute)
	case d < time.Minute && d%time.Second == 0:
		return fmt.Sprintf("%d s", d/time.Second)
	}
	return durees.Precise(d) // « 1 min 30 s », « 1 h 30 »
}

// ancre : identifiant HTML tiré d'un titre (« Réseau » → « reseau »).
func ancre(titre string) string {
	r := strings.NewReplacer("à", "a", "â", "a", "ä", "a", "é", "e", "è", "e", "ê", "e", "ë", "e", "î", "i", "ï", "i",
		"ô", "o", "ö", "o", "ù", "u", "û", "u", "ü", "u", "ç", "c", "œ", "oe")
	var b strings.Builder
	tiret := false
	for _, c := range r.Replace(strings.ToLower(titre)) {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			b.WriteRune(c)
			tiret = false
		} else if !tiret && b.Len() > 0 {
			b.WriteByte('-')
			tiret = true
		}
	}
	return "r-" + strings.TrimSuffix(b.String(), "-")
}

// AdresseDocs : documentation en ligne, cible des liens « En savoir plus »
// des aides (dépôt public du projet).
const AdresseDocs = "https://github.com/prohand/mirador-stack/blob/main/docs/"

// majusculeDebut : première lettre en majuscule (accents compris : « é » → « É »).
func majusculeDebut(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

// majusculeMessage : majusculeDebut pour un message, sauf s'il commence par
// un nom : « dhcp1 : sauvegarde manuelle » reste tel quel (SPEC § 570). Un
// nom : une machine connue, ou un mot avec un chiffre, un point, « / », « _ »
// ou « @ » (sonde, domaine, adresse), qu'aucun mot français ne contient.
func majusculeMessage(s string, noms []string) string {
	mot, _, _ := strings.Cut(s, " ")
	mot = strings.TrimRight(mot, ".,:;!?…")
	if slices.Contains(noms, mot) || strings.ContainsAny(mot, "0123456789./_@") {
		return s
	}
	return majusculeDebut(s)
}

// virgule : « 20.5 Go » devient « 20,5 Go » (écriture française).
func virgule(s string) string { return strings.Replace(s, ".", ",", 1) }

func tailleLisible(n int64) string {
	switch {
	// Seuil à 1023,95 Mio : au-dessus, « 1024,0 Mo » s'affichait (revue du 27/11).
	case n >= 1<<30-(1<<20)/20:
		return virgule(fmt.Sprintf("%.1f Go", float64(n)/(1<<30)))
	case n >= 1<<20-(1<<10)/2:
		return virgule(fmt.Sprintf("%.1f Mo", float64(n)/(1<<20)))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f Ko", float64(n)/(1<<10))
	case n == 0:
		return "0"
	default:
		return fmt.Sprintf("%d octets", n)
	}
}

// ecartTaille : « +1,2 Go », « -300,0 Mo », « = » (moins d'un Mo), « — » (inconnu).
func ecartTaille(n *int64) string {
	switch {
	case n == nil:
		return "—"
	case *n >= 1<<20:
		return "+" + tailleLisible(*n)
	case *n <= -(1 << 20):
		return "−" + tailleLisible(-*n)
	}
	return "="
}

// gabaritsLus : gabarits déjà préparés, par langue, partagés par toutes
// les consoles du processus. Une seule console en production (rien ne
// change) ; des centaines dans les tests, où les relire à chaque fois
// coûtait ~16 % du temps (SPEC § 180). Ils ne bougent plus une fois lus
// (fonctions liées à la langue seulement) et s'affichent sans risque en
// parallèle.
var gabaritsLus struct {
	mu sync.Mutex
	l  map[i18n.Langue]*gabarits
}

// gabaritsDe : gabarits de la langue, lus au premier besoin.
func gabaritsDe(l i18n.Langue) (*gabarits, error) {
	gabaritsLus.mu.Lock()
	defer gabaritsLus.mu.Unlock()
	if g, ok := gabaritsLus.l[l]; ok {
		return g, nil
	}
	g, err := chargerGabarits(l)
	if err != nil {
		return nil, err
	}
	if gabaritsLus.l == nil {
		gabaritsLus.l = map[i18n.Langue]*gabarits{}
	}
	gabaritsLus.l[l] = g
	return g, nil
}

// chargerGabarits lit le plan : chaque page = un cadre (base.html,
// seule.html…) + son propre fichier + les morceaux communs dont elle se sert.
//
// Mesures : SPEC § 115 (21/11), tout relire pour chaque page gardait ~40 Mo ;
// un seul ensemble partagé, 18 Mio par langue avec 119 pages. SPEC § 523 :
// pages préparées à la demande, 2 à 7 Mio. TestToutesLesPages prépare les
// 119 dans les deux langues : une faute dans un gabarit n'attend pas qu'on
// ouvre la page.
func chargerGabarits(l i18n.Langue) (*gabarits, error) {
	g := &gabarits{l: l, plan: map[string]morceau{}, noms: map[string]source{}, prets: map[string]*pagePrete{}}
	if err := g.reperer("gabarits/morceaux.html"); err != nil {
		return nil, err
	}
	for _, x := range []struct{ base, dossier string }{
		{"gabarits/base.html", "gabarits/pages"},
		{"gabarits/seule.html", "gabarits/connexion"},
		{"gabarits/fragment.html", "gabarits/fragments"},
		{"gabarits/ecran.html", "gabarits/ecran"},   // écran mural (SPEC § 31)
		{"gabarits/direct.html", "gabarits/direct"}, // grand écran des attaques (SPEC § 510)
	} {
		base, err := fs.ReadFile(fichiers, x.base)
		if err != nil {
			return nil, err
		}
		if bytes.Count(base, []byte(`{{template "contenu" .}}`)) != 1 {
			return nil, fmt.Errorf("gabarit %s : un seul {{template \"contenu\" .}} attendu", x.base) // i18n:non
		}
		entrees, err := fs.ReadDir(fichiers, x.dossier)
		if err != nil {
			return nil, err
		}
		for _, e := range entrees {
			f := x.dossier + "/" + e.Name()
			if err := g.reperer(f); err != nil {
				return nil, err
			}
			if _, ok := g.plan[contenuDe(f)]; !ok {
				return nil, fmt.Errorf("gabarit %s : {{define \"contenu\"}} attendu", e.Name()) // i18n:non
			}
			nom := strings.TrimSuffix(e.Name(), ".html")
			if v, ok := g.noms[nom]; ok {
				return nil, fmt.Errorf("gabarit %s : même nom que %s", f, v.fichier) // i18n:non
			}
			g.noms[nom] = source{x.base, f}
		}
	}
	return g, nil
}

// contenuDe : chaque page définit « contenu » ; dans le plan, avec son fichier.
func contenuDe(fichier string) string { return "contenu:" + fichier }

// reperer note où commence et finit chaque {{define}} du fichier (ils ne
// s'emboîtent pas : l'un finit au plus tard où l'autre commence). Un nom
// défini deux fois remplacerait l'autre sans bruit : refusé.
func (g *gabarits) reperer(fichier string) error {
	b, err := fs.ReadFile(fichiers, fichier)
	if err != nil {
		return err
	}
	l := reDefine.FindAllSubmatchIndex(b, -1)
	for i, m := range l {
		nom, fin := string(b[m[2]:m[3]]), len(b)
		if i+1 < len(l) {
			fin = l[i+1][0]
		}
		if nom == "contenu" {
			nom = contenuDe(fichier)
		}
		if v, ok := g.plan[nom]; ok {
			return fmt.Errorf("gabarit %s : « %s » déjà défini dans %s", fichier, nom, v.fichier) // i18n:non
		}
		g.plan[nom] = morceau{fichier, m[0], fin}
	}
	return nil
}

// page : gabarit prêt ; préparé au besoin. nil : page inconnue.
func (g *gabarits) page(nom string) (*template.Template, error) {
	src, ok := g.noms[nom]
	if !ok {
		return nil, nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.tour++
	if p := g.prets[nom]; p != nil {
		p.vue = g.tour
		return p.t, nil
	}
	t, err := g.preparer(src)
	if err != nil {
		return nil, fmt.Errorf("gabarit %s : %w", src.fichier, err) // i18n:non
	}
	if len(g.prets) >= maxPagesPretes {
		vieille, vue := "", g.tour
		for n, p := range g.prets {
			if p.vue < vue {
				vieille, vue = n, p.vue
			}
		}
		delete(g.prets, vieille) // en cours d'affichage ailleurs : elle finit
	}
	g.prets[nom] = &pagePrete{t, g.tour}
	return t, nil
}

func (g *gabarits) preparer(src source) (*template.Template, error) {
	base, err := fs.ReadFile(fichiers, src.cadre)
	if err != nil {
		return nil, err
	}
	// Morceaux appelés par le cadre, par la page, puis par ces morceaux.
	// Tout ce que la page définit est pris : certains sont appelés par le Go.
	lus := map[string][]byte{}
	var texte strings.Builder
	pris := map[string]bool{}
	aLire := appels(string(base))
	for nom, m := range g.plan {
		if m.fichier == src.fichier {
			aLire = append(aLire, nom)
		}
	}
	for len(aLire) > 0 {
		nom := aLire[len(aLire)-1]
		aLire = aLire[:len(aLire)-1]
		if nom == "contenu" {
			nom = contenuDe(src.fichier)
		}
		if pris[nom] {
			continue
		}
		pris[nom] = true
		m, ok := g.plan[nom]
		if !ok {
			return nil, fmt.Errorf("morceau « %s » introuvable", nom) // i18n:non
		}
		if lus[m.fichier] == nil {
			if lus[m.fichier], err = fs.ReadFile(fichiers, m.fichier); err != nil {
				return nil, err
			}
		}
		s := string(lus[m.fichier][m.debut:m.fin])
		texte.WriteString(preTraduire(g.l, s))
		aLire = append(aLire, appels(s)...)
	}
	return template.New(src.fichier).Funcs(fonctions(g.l)).Parse(texte.String() + preTraduire(g.l, string(base)))
}

// appels : noms des morceaux appelés par ce texte.
func appels(s string) (l []string) {
	for _, m := range reAppel.FindAllStringSubmatch(s, -1) {
		l = append(l, m[1])
	}
	return l
}

var reAppel = regexp.MustCompile(`\{\{-?\s*template\s+"([^"]+)"`)

// reDefine : noms définis dans un fichier de gabarit.
var reDefine = regexp.MustCompile(`\{\{-?\s*define\s+"([^"]+)"`)

// executer rend dans un tampon d'abord : une erreur de gabarit ne laisse
// pas une page à moitié envoyée.
func (g *gabarits) executer(w http.ResponseWriter, code int, nom string, donnees any) {
	t, err := g.page(nom)
	if err != nil {
		http.Error(w, "erreur d'affichage : "+err.Error(), http.StatusInternalServerError)
		return
	}
	if t == nil {
		http.Error(w, "page inconnue", http.StatusInternalServerError)
		return
	}
	var b bytes.Buffer
	if err := t.Execute(&b, donnees); err != nil {
		http.Error(w, "erreur d'affichage : "+err.Error(), http.StatusInternalServerError)
		return
	}
	page := b.Bytes()
	p, _ := donnees.(Page)
	if !p.Admin {
		page = sansFiches(page)
	}
	page = garderNoms(page, p.fiches)
	page = poserIconePage(page, iconePage(nom, p))
	if p.Limite {
		page = fermerLiens(page, ouverteLimite)
	}
	if !p.Admin && p.fiches != nil { // compte lecture ou limité (SPEC § 571) ; page de connexion : fiches vide
		if !p.Limite {
			page = fermerLiens(page, ouverteLecture)
		}
		var bloque bool
		page, bloque = bloquerFormulaires(page)
		page = poserLecture(page, g.l, bloque)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	ecrireAvecScripts(w, page)
}

// marqueScripts : repère posé par base.html dans <head>, remplacé à
// l'envoi par les scripts facultatifs dont la page a besoin (ou par rien).
const marqueScripts = "<!--mirador:scripts-->"

// scriptFacultatif : balises ajoutées seulement si la page contient
// l'attribut (le script ne sert qu'aux éléments qui le portent).
type scriptFacultatif struct {
	attribut []byte
	balises  string
}

// scriptsFacultatifs : SPEC § 182 (revue de l'interface du 10/12). Avant,
// toutes les pages chargeaient uPlot (js + css), graphes.js et passkey.js :
// ~40 Kio compressés à lire et 4 scripts à exécuter pour rien sur la
// plupart des pages. La détection se fait sur la page rendue (le résultat
// réel, pas une liste de pages à tenir à jour) : une recherche d'octets
// sur la page, ~0,05 ms pour 250 Kio. push.js reste sur toutes les pages
// (pastille de l'icône, service worker), comme mirador.js.
//   - data-courbe : courbes dessinées par graphes.js avec uPlot ;
//   - data-passkey : boutons des passkeys (Mon compte).
//
// Préparé au premier besoin : les empreintes des fichiers (?v=) sont
// calculées par init().
var scriptsFacultatifs = sync.OnceValue(func() []scriptFacultatif {
	return []scriptFacultatif{
		{[]byte("data-courbe"), `<link rel="stylesheet" href="` + adresseStatique("uplot/uPlot.min.css") + `">` + "\n" +
			`<script src="` + adresseStatique("uplot/uPlot.iife.min.js") + `" defer></script>` + "\n" +
			`<script src="` + adresseStatique("graphes.js") + `" defer></script>`},
		{[]byte("data-passkey"), `<script src="` + adresseStatique("passkey.js") + `" defer></script>`},
	}
})

// ecrireAvecScripts : écrit la page ; le repère marqueScripts (s'il y est)
// est remplacé par les balises des scripts utiles à la page. Pas de copie
// de la page : trois écritures (avant, balises, après).
func ecrireAvecScripts(w io.Writer, page []byte) {
	i := bytes.Index(page, []byte(marqueScripts))
	if i < 0 {
		_, _ = w.Write(page)
		return
	}
	suite := page[i+len(marqueScripts):]
	var balises []string
	for _, s := range scriptsFacultatifs() {
		if bytes.Contains(suite, s.attribut) {
			balises = append(balises, s.balises)
		}
	}
	_, _ = w.Write(page[:i])
	_, _ = io.WriteString(w, strings.Join(balises, "\n"))
	_, _ = w.Write(suite)
}

// Pages de connexion (sans menu).
type pageSeule struct {
	Titre string
	D     donneesConnexion
}

func (g *gabarits) rendreSeule(w http.ResponseWriter, nom, titre string, d donneesConnexion) {
	g.rendreSeuleCode(w, http.StatusOK, nom, titre, d)
}

func (g *gabarits) rendreSeuleCode(w http.ResponseWriter, code int, nom, titre string, d donneesConnexion) {
	d.Erreur = accorderTexteL(g.l, i18n.Message(g.l, d.Erreur))
	g.executer(w, code, nom, pageSeule{Titre: i18n.T(g.l, titre), D: d})
}

// gabaritRelais : page relais d'un lien ouvert depuis un autre site (voir
// versConnexion). Elle recharge tout de suite la même adresse ; le lien
// reste là si le navigateur ne suit pas le rechargement.
var gabaritRelais = template.Must(template.New("relais").Parse(`<!doctype html>
<html lang="{{.Langue}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="refresh" content="0;url={{.Vers}}"><title>Mirador</title></head>
<body><p><a href="{{.Vers}}">{{.Texte}}</a></p></body></html>
`))

// relais : vers est un chemin de ce site, déjà vérifié (suiteLocale). Texte
// dans la langue de ces gabarits (SPEC § 159).
func (g *gabarits) relais(w http.ResponseWriter, vers string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = gabaritRelais.Execute(w, struct{ Vers, Texte, Langue string }{vers, i18n.T(g.l, "Ouvrir la page"), string(g.l)})
}

// lienMenu : une entrée du menu latéral.
type lienMenu struct {
	Href, Icone, Libelle string
	Cle                  string // clé de l'entrée (compteurs mis à jour par le script, SPEC § 221)
	Court                string // libellé de la barre du bas (téléphone)
	Actif                bool
	Compteur             int
	ClasseCompteur       string // vide (rouge) ou « attention » (orange)
	AideCompteur         string // bulle d'aide du compteur
}

// ongletsReglages : données du morceau « onglets-reglages ».
type ongletsReglages struct {
	Actif        string
	Olvid, Admin bool
}

// sectionReglages : une page de Réglages. La MÊME liste sert aux onglets et
// à la page d'accueil des réglages : mêmes noms, même ordre.
type sectionReglages struct {
	Cle, Titre, Href, Aide string
	// Groupe : rangée du haut des onglets (SPEC § 224.8), et carte de la page
	// d'accueil des réglages (SPEC § 584).
	Groupe string
}

// iconesReglages : icône et teinte de la carte de chaque groupe.
var iconesReglages = map[string][2]string{"Fonctions": {"eclair", "bleu"}, "Alertes et envois": {"alertes", "bleu"}, "Données": {"stockage", "violet"},
	"Serveur": {"reglages", "vert"}, "Accès": {"bouclier", "vert"}, "Inventaire": {"machines", "bleu"}}

// groupesReglages : ordre et titre des groupes d'onglets des réglages.
var groupesReglages = []string{"Fonctions", "Alertes et envois", "Données", "Serveur", "Accès", "Inventaire"}

// ongletsReglages : groupes (avec le lien de leur première page) et pages
// du groupe de la page ouverte. Compte lecture : sans les pages réservées
// aux administrateurs (« Accès » s'ouvre alors sur le journal d'audit).
type ongletsReglagesVue struct {
	Groupes []sectionReglages // Titre = groupe ; Cle = « actif » pour le groupe ouvert
	Pages   []sectionReglages
}

func ongletsReglagesDe(actif string, olvid, admin bool) ongletsReglagesVue {
	var v ongletsReglagesVue
	groupeActif := ""
	for _, x := range sectionsReglages {
		if x.Cle == actif {
			groupeActif = x.Groupe
		}
	}
	for _, g := range groupesReglages {
		premier := ""
		for _, x := range sectionsReglages {
			if x.Groupe == g && (x.Cle != "olvid" || olvid) && (admin || !reglagesAdmin[x.Href]) {
				if premier == "" {
					premier = x.Href
				}
				if g == groupeActif {
					v.Pages = append(v.Pages, x)
				}
			}
		}
		e := sectionReglages{Titre: g, Href: premier}
		if g == groupeActif {
			e.Cle = "actif"
		}
		v.Groupes = append(v.Groupes, e)
	}
	return v
}

// sectionsReglages : pages rangées sous /settings (onglets).
var sectionsReglages = []sectionReglages{
	{Cle: "fonctions", Titre: "Fonctions", Href: cheminFonctions, Aide: "Tout ce qui s'active ou se coupe : modules, IPAM, failles, pays des adresses, Explorer…", Groupe: "Fonctions"},
	{Cle: "notifications", Titre: "Notifications", Href: "/settings/notifications", Aide: "Canaux, principal et secours, routage, heartbeat", Groupe: "Alertes et envois"},
	{Cle: "olvid", Titre: "Olvid", Href: "/settings/olvid", Aide: "Daemon Olvid, lien d'invitation, contacts", Groupe: "Alertes et envois"},
	{Cle: "conservation", Titre: "Conservation des données", Href: "/settings/retention", Aide: "Durées, plafonds, état réel, estimation", Groupe: "Données"},
	{Cle: "sauvegardes", Titre: "Sauvegarde de Mirador", Href: "/settings/backups", Aide: "Fréquence, destinations, rétention, sauvegarde immédiate", Groupe: "Données"},
	{Cle: "serveur", Titre: "Mise à jour du serveur", Href: "/settings/server", Aide: "Version installée, dernière version publiée, mise à jour en un clic (image signée, retour automatique)", Groupe: "Serveur"},
	{Cle: "certificats", Titre: "Certificats", Href: "/settings/certificates", Aide: "Compte DNS pour Let's Encrypt (syslog TLS des collecteurs), avancement et renouvellement", Groupe: "Serveur"},
	{Cle: "statut", Titre: "Page de statut", Href: "/settings/status-page", Aide: "Page publique à partager : état des applications choisies, sans détail technique", Groupe: "Alertes et envois"},
	{Cle: "domotique", Titre: "Domotique", Href: cheminDomotique, Aide: "État de Mirador pour Home Assistant, Gladys ou un script : lecture seule, avec un jeton", Groupe: "Alertes et envois"},
	{Cle: "sites", Titre: "Sites, types et groupes", Href: "/settings/sites", Aide: "Listes proposées à l'ajout d'une machine et dans sa fiche", Groupe: "Inventaire"},
	{Cle: "ipam", Titre: "IPAM", Href: "/settings/ipam", Aide: "Adresses IP remplies toutes seules : sources, délais, noms (désactivé par défaut)", Groupe: "Fonctions"},
	{Cle: "trafic-web", Titre: "Trafic web", Href: "/settings/web-traffic", Aide: "Chemins et adresses des clients, ce qui est gardé, suppression des données", Groupe: "Fonctions"},
	{Cle: "utilisateurs", Titre: "Utilisateurs", Href: "/users", Aide: "Comptes, rôles, 2FA", Groupe: "Accès"},
	{Cle: "securite", Titre: "Sécurité", Href: "/security", Aide: "Sessions, verrouillage, liste d'adresses", Groupe: "Accès"},
	{Cle: "sso", Titre: "Connexion unique", Href: "/settings/sso", Aide: "OpenID Connect (Keycloak, Authentik, Entra ID, Google…) : fournisseur, comptes, groupes", Groupe: "Accès"},
	{Cle: "audit", Titre: "Journal d'audit", Href: "/audit", Aide: "Qui, quand, avant / après", Groupe: "Accès"},
	{Cle: "interface", Titre: "Interface", Href: "/settings/interface", Aide: "Fuseau, langue, thème, menu, adresses, debug", Groupe: "Serveur"},
	{Cle: "export", Titre: "Export / import", Href: "/settings/export", Aide: "Toute la configuration en YAML, avec ou sans les secrets chiffrés", Groupe: "Données"},
}

// reglagesAdmin : pages de Réglages fermées au rôle lecture ; ni carte ni
// onglet pour lui (revue du 22/12, SPEC § 285 : ils menaient à un refus).
var reglagesAdmin = map[string]bool{"/settings/sso": true, "/settings/olvid": true, cheminDomotique: true, "/users": true, "/security": true}

// pagesLieesReglages : réglages rangés ailleurs dans le menu (à leur place
// logique), rappelés sur la carte de leur groupe (SPEC § 584).
var pagesLieesReglages = []sectionReglages{
	{Titre: "Silences et maintenances", Href: "/mute", Groupe: "Alertes et envois", Aide: "Silences, règles de silence, dépendances"},
	{Titre: "Éléments et étiquettes", Href: "/items", Groupe: "Inventaire", Aide: "Machines, conteneurs, sondes et applications dans une seule liste, triés par étiquette"},
	{Titre: "Configuration des agents", Href: "/settings/agents", Groupe: "Inventaire", Aide: "Par défaut, par groupe, par machine ; test du masquage"},
	{Titre: "Mises à jour des agents", Href: "/updates", Groupe: "Inventaire", Aide: "Versions signées, déploiement progressif"},
}

// Page : données communes de toutes les pages de l'interface.
type Page struct {
	Titre, Menu   string
	Utilisateur   string
	Admin         bool
	CSRF          string
	Flash, Alerte string
	ParEnvoi      bool              // page rendue par un envoi (39-changed-meanwhile.js)
	Saisie        map[string]string // texte d'un formulaire refusé, réaffiché une fois
	ModeOmbre     bool
	ModeAdmin     string // heure de fin du mode administration (vide : fermé)
	// Retour du 21/11 : secondes restantes du mode (le navigateur sait
	// quand il se ferme, même page restée ouverte) ; ModeAdminPossible :
	// administrateur et mode activé dans Réglages › Sécurité (bandeau
	// « fermé » avec un bouton pour le rouvrir).
	ModeAdminReste    int
	ModeAdminPossible bool
	AConfirmer        []AConfirmer
	Version           string
	Theme             string // data-theme forcé (clair, sombre) ; vide = suit le système
	ThemeChoix        string // choix affiché dans le sélecteur : clair, sombre, auto
	SansAides         bool   // aides masquées (bouton du menu, SPEC § 26)
	Formes            bool   // signes en plus des couleurs (Mon compte, SPEC § 248.6)
	Apparence         string // data-apparence : ardoise, sobre, editorial, boreal, terminal, prune, encre, leazone ; vide = classique (SPEC § 253, 290)
	Chemin            string // page affichée (retour après le choix du thème sans JavaScript)
	Disposition       string // gauche ou haut (réglage « Interface »)
	Replie            bool   // menu replié par défaut
	Densite           string // « compacte » ou vide (Réglages › Interface, SPEC § 226.12)
	NbAlertes         int    // alertes actives (compteur du menu)
	ClasseAlertes     string // couleur du compteur : la plus grave ("" rouge, attention, info) — SPEC § 208
	NbAValider        int    // machines avec des éléments « à valider » (compteur du menu)
	NbConteneurs      int    // conteneurs non sains ou arrêtés à tort (compteur du menu, SPEC § 42)
	NbSondes          int    // sondes en échec (compteur du menu, SPEC § 48)
	NbCyber           int    // points de sécurité graves (SPEC § 350)
	NbSante           int    // services de mirador à regarder (SPEC § 121)
	NbTaches          int    // tâches planifiées en échec ou en retard (SPEC § 80)
	NbSauvegardes     int    // sauvegardes en échec, en retard ou inhabituelles (SPEC § 236)
	NbMajSecurite     int    // machines à paquets de sécurité (pastille de l'onglet Mises à jour système, SPEC § 233)
	// ClassesAccueil : ordre et cartes masquées de la vue d'ensemble (SPEC § 83).
	ClassesAccueil map[string]string
	// Menu réorganisable (SPEC § 79) : entrées dans l'ordre par défaut avec
	// leurs classes d'ordre ; barre du bas du téléphone.
	MenuElements []elementMenu
	MenuPlies    string // classes des groupes repliés au départ (SPEC § 424)
	MenuBas      []lienMenu
	MenuBasCles  []string
	Olvid        bool // canal Olvid activé : l'onglet « Olvid » apparaît
	Energie      bool // une consommation est mesurée (SPEC § 433) : entrée du menu
	Bases        bool // une base de données est suivie (SPEC § 406) : entrée du menu
	Crowdsec     bool // CrowdSec est réglé (SPEC § 504) : entrée du menu
	Tunnels      bool // un serveur Pangolin est réglé (SPEC § 411) : entrée du menu
	Mail         bool // un serveur de messagerie est réglé (SPEC § 375) : entrée du menu
	Explorer     bool // page Explorer activée (Réglages › Interface) : entrée du menu
	Ipam         bool // adresses IP activées (Réglages › IPAM) : entrée du menu
	// Caches : modules masqués (Réglages › Fonctions, SPEC § 167).
	Caches map[string]bool
	// Limite : compte limité à un site ou à un groupe (SPEC § 176) : menu
	// réduit (Machines, Alertes, Logs), compteurs de son périmètre seulement.
	Limite bool
	// Fil : fil d'Ariane des pages de détail (SPEC § 193).
	Fil []lienFil
	// fiches : adresses des fiches de machines ou de domaines (liens_noms.go) ;
	// remplie par afficher.
	fiches func(domaine bool) map[string]bool
	D      any
}

// rendre affiche une page avec le menu (message « flash » consommé).
func (c *Console) rendre(q *req, nom, titre, menu string, d any) {
	c.rendreCode(q, http.StatusOK, nom, titre, menu, d)
}

// fichierPrecharge : règles de préchargement des pages (R1, SPEC § 200) :
// le navigateur (Chrome, Edge) va chercher une page quand la souris
// reste 200 ms sur son lien ; le clic l'affiche aussitôt. Les autres
// navigateurs ignorent l'en-tête.
// Un seul sélecteur CSS, jamais « href_matches » : WebKit relit chaque
// motif d'adresse pour chaque lien ajouté (1,3 ms par lien), et la page
// Requêtes HTTP s'y figeait (SPEC § 604).
const fichierPrecharge = "precharge.json"

// estPrecharge : requête de préchargement (pas encore une visite).
func estPrecharge(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Sec-Purpose"), "prefetch")
}

func (c *Console) rendreCode(q *req, code int, nom, titre, menu string, d any) {
	p := Page{Titre: q.T(titre), Menu: menu, Utilisateur: q.u.Nom, Admin: q.admin(), CSRF: q.s.CSRF,
		Version: c.opt.Version, D: d, ParEnvoi: q.r.Method == http.MethodPost}
	// Onglet du navigateur (SPEC § 227.3) : les pages de Réglages
	// portent « · Réglages », pour ne pas confondre « IPAM » (réglages)
	// avec la page IPAM, ou « Trafic web » avec la page Trafic web.
	if menu == "reglages" && titre != "Réglages" {
		p.Titre += " · " + q.T("Réglages")
	}
	// Un préchargement ne prend pas le message « flash » : la page
	// préchargée peut ne jamais être affichée.
	if !estPrecharge(q.r) && !deFond(q.r) {
		c.sessions.Modifier(q.s.Empreinte, func(s *auth.Session) {
			p.Flash, p.Alerte, s.Flash, s.Alerte = s.Flash, s.Alerte, "", ""
			p.Saisie, s.Saisie = s.Saisie, nil
		})
	}
	q.w.Header().Set("Speculation-Rules", `"`+adresseStatique(fichierPrecharge)+`"`)
	if c.opt.Aiguilleur != nil {
		p.ModeOmbre = c.opt.Aiguilleur.Mode() == "ombre"
	}
	if p.Admin && q.t.Before(q.s.AdminJusqua) {
		p.ModeAdmin = q.s.AdminJusqua.In(fuseau.Load()).Format("15:04")
		p.ModeAdminReste = int(q.s.AdminJusqua.Sub(q.t).Seconds())
	}
	p.ModeAdminPossible = p.Admin && c.dureeModeAdmin() > 0
	p.AConfirmer, _ = ListerAConfirmer(q.r.Context(), c.db)
	p.Olvid = c.olvidActive(q.r.Context())
	p.Ipam = c.ipamActif(q.r.Context())
	p.Caches = c.modulesCaches()
	// Thème : celui choisi par l'utilisateur (sélecteur du menu), sinon
	// celui du serveur (Réglages › Interface) ; « auto » suit le système.
	p.Chemin = q.r.URL.RequestURI()
	p.Mail = c.opt.Messagerie != nil && c.opt.Messagerie.Regle()
	p.Tunnels = c.opt.Pangolin != nil && c.opt.Pangolin.Regle()
	p.Crowdsec = c.crowdsecActif()
	p.Bases = c.basesVues.Load()
	p.Energie = c.energieActif() && c.energieVue.Load()
	p.ThemeChoix = "auto"
	if r := c.interfaceCourante.Load(); r != nil {
		p.ThemeChoix = r.Theme
		p.Disposition, p.Replie = r.Menu, r.MenuReplie
		p.Densite = r.Densite
		p.Explorer = r.Explorer
	}
	if auth.ThemesUtilisateur[q.u.Theme] {
		p.ThemeChoix = q.u.Theme
	}
	p.SansAides = q.u.SansAides
	p.Formes = q.u.Formes
	if auth.ApparencesUtilisateur[q.u.Apparence] {
		p.Apparence = q.u.Apparence
	}
	if p.ThemeChoix != "auto" {
		p.Theme = p.ThemeChoix
	}
	if p.Disposition == "" {
		p.Disposition = "gauche"
	}
	c.remplirCompteurs(q, &p)
	// Pastille de l'onglet « Mises à jour système » : pages du groupe
	// Machines seulement (une requête gardée dans le cache).
	if menu == "machines" && c.lecteur != nil {
		p.NbMajSecurite = c.nbMachinesSecurite(q.r.Context(), q.t)
	}
	p.Fil = c.filAriane(q, p.Limite)
	if p.Limite {
		// Ni compteurs du parc, ni actions à confirmer, ni bandeaux de
		// fonctionnement du serveur : rien hors de son périmètre.
		p.AConfirmer, p.ModeOmbre, p.Olvid, p.Ipam, p.Explorer, p.Mail, p.Tunnels, p.Bases, p.Crowdsec = nil, false, false, false, false, false, false, false, false
	}
	construireMenu(&p, q.u)
	p.ClassesAccueil = classesAccueil(q.u)
	// Temps de calcul de la page côté serveur (SPEC § 221), lisible dans les
	// outils du navigateur (Réseau › Minutage) : sépare la lenteur du
	// serveur de celle du réseau ou du proxy. Seulement la durée, rien
	// d'autre ; la mise en forme (gabarit) suit et n'y est pas comptée.
	if !q.debut.IsZero() {
		q.w.Header().Set("Server-Timing", "page;desc=\"calcul\";dur="+strconv.FormatFloat(float64(time.Since(q.debut).Microseconds())/1000, 'f', 1, 64))
	}
	c.afficher(q, code, nom, p)
}

// remplirCompteurs : compteurs du menu (alertes, machines à valider,
// conteneurs, sondes, tâches, santé de mirador). Servi aussi par
// /fragments/menu, qui les remet à jour sans recharger la page (menu.go) :
// une seule fonction, pour que la page et la mise à jour disent la même chose.
// Compte limité à un site ou à un groupe (SPEC § 176) : seulement les
// alertes de son périmètre, aucun compteur du parc.
func (c *Console) remplirCompteurs(q *req, p *Page) {
	perim := perimetreDe(q.r.Context())
	p.Limite = perim != nil
	if c.opt.Alertes != nil {
		as := c.opt.Alertes.EnCours()
		// Prises en charge lues en base seulement s'il y a une alerte
		// active (une requête courte, sur l'index des alertes en cours).
		var prises map[int64]infoPrise
		for i := range as {
			if as[i].Etat == "active" {
				prises = c.prisesEnCharge(q.r.Context())
				break
			}
		}
		raison := func(*alertes.Alerte) string { return "" }
		if c.opt.Aiguilleur != nil {
			raison = c.opt.Aiguilleur.RaisonSourdine
		}
		p.NbAlertes, p.ClasseAlertes = compteurAlertes(as, perim.voit, prises, raison)
	}
	if p.Limite {
		return
	}
	if c.lecteur != nil {
		p.NbAValider = len(c.aValider(q.r.Context(), q.t))
		p.NbConteneurs = c.nbConteneursProblemes(q.r.Context(), q.t)
		p.NbSondes = c.nbSondesEnEchec(q.r.Context(), q.t)
		p.NbTaches = c.nbTachesEnProbleme(q.r.Context(), q.t)
		p.NbSauvegardes = c.nbSauvegardesEnProbleme(q.r.Context(), q.t)
	}
	p.NbSante = c.nbSante()
	if q.admin() {
		_, p.NbCyber = c.nbCyber(q.r.Context(), q.t)
	}
}

// drapeau : emoji du drapeau d'un code pays (2 lettres), vide sinon.
func drapeau(code string) string {
	if len(code) != 2 || code[0] < 'A' || code[0] > 'Z' || code[1] < 'A' || code[1] > 'Z' {
		return ""
	}
	return string([]rune{rune(code[0]) - 'A' + 0x1F1E6, rune(code[1]) - 'A' + 0x1F1E6})
}

// sorteLisible : sorte d'un élément pour l'affichage (majuscule, sigles).
func sorteLisible(s string) string {
	if s == "" {
		return s
	}
	mots := strings.Fields(s)
	for i, m := range mots {
		switch m {
		case "http", "tcp", "dns":
			mots[i] = strings.ToUpper(m)
		}
	}
	return majusculeDebut(strings.Join(mots, " "))
}

// colonnesParcCachees : « site,type », « site », « type » ou « » selon le
// nombre de sites et de types différents du parc.
func colonnesParcCachees(parc []ligneParc) string {
	sites, types := map[string]bool{}, map[string]bool{}
	for _, l := range parc {
		sites[l.Site], types[l.Env] = true, true
	}
	var c []string
	if len(sites) < 2 {
		c = append(c, "site")
	}
	if len(types) < 2 {
		c = append(c, "type")
	}
	return strings.Join(c, ",")
}

// coupeURL : texte échappé, <wbr> après chaque « / . ? & : - @ » (voir FuncMap).
func coupeURL(u string) template.HTML {
	var b strings.Builder
	for _, r := range u {
		b.WriteString(template.HTMLEscapeString(string(r)))
		switch r {
		case '/', '.', '?', '&', ':', '-', '@':
			b.WriteString("<wbr>")
		}
	}
	return template.HTML(b.String()) // #nosec G203 -- chaque caractère est échappé, seul <wbr> est ajouté
}

// nombreLisible : 38214 → « 38 214 » (espace fine insécable).
// valeurCourte : valeur d'alerte lisible, 3 chiffres et un multiple
// (« 1,8 G », « 14,7 », « 250 m ») ; revue du 11/12 : « 1.797e+09 » dans
// l'historique des alertes. En français (virgule) : passer par « valeur »
// pour l'anglais.
func valeurCourte(v float64) string {
	if v == 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return strconv.FormatFloat(v, 'g', -1, 64)
	}
	a, suffixe := math.Abs(v), ""
	switch {
	case a >= 1e15:
		return strings.ReplaceAll(strconv.FormatFloat(v, 'g', 3, 64), ".", ",")
	case a >= 1e12:
		v, suffixe = v/1e12, " T"
	case a >= 1e9:
		v, suffixe = v/1e9, " G"
	case a >= 1e6:
		v, suffixe = v/1e6, " M"
	case a >= 1e4:
		v, suffixe = v/1e3, " k"
	case a >= 1e3: // 1 000 à 9 999 : entier, tel quel
		return strconv.FormatFloat(math.Round(v), 'f', 0, 64)
	case a < 0.01:
		return strings.ReplaceAll(strconv.FormatFloat(v, 'g', 3, 64), ".", ",")
	}
	return strings.ReplaceAll(strconv.FormatFloat(arrondi3(v), 'f', -1, 64), ".", ",") + suffixe
}

// arrondi3 : 3 chiffres significatifs.
func arrondi1(v float64) float64 { return math.Round(v*10) / 10 }

func arrondi3(v float64) float64 {
	f, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 3, 64), 64)
	return f
}

// tailleDF : taille écrite par « df -h » (« 65G / 105G », « 62% »), remise
// comme les autres : « 65 Go / 105 Go », « 62 % » (SPEC § 596).
func tailleDF(s string) string {
	s = rePointDF.ReplaceAllString(s, "$1,$2")
	s = reTailleDF.ReplaceAllString(s, "$1 ${2}o")
	return rePourcentDF.ReplaceAllString(s, "$1 %")
}

var (
	rePointDF    = regexp.MustCompile(`(\d)\.(\d)`)
	reTailleDF   = regexp.MustCompile(`(\d)([KMGTP])\b`)
	rePourcentDF = regexp.MustCompile(`(\d)%`)
)

func nombreLisible(n int) string {
	s := strconv.Itoa(n)
	signe := ""
	if n < 0 {
		signe, s = "-", s[1:]
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "\u202f" + s[i:]
	}
	return signe + s
}

// familleIP rend « IPv4 », « IPv6 » ou "" (texte qui n'est pas une adresse).
// Une IPv4 écrite dans une IPv6 (« ::ffff:192.0.2.1 ») compte comme IPv4 :
// c'est l'adresse réelle de la machine.
func familleIP(s string) string {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil {
		return ""
	}
	if a.Unmap().Is4() {
		return "IPv4"
	}
	return "IPv6"
}

// texteBrut : le texte d'une valeur de gabarit, qu'elle sorte de {{t}}
// (déjà échappée : remise en clair) ou qu'elle soit une simple chaîne.
func texteBrut(v any) string {
	switch x := v.(type) {
	case template.HTML:
		return html.UnescapeString(string(x))
	case string:
		return x
	}
	return fmt.Sprint(v)
}

// preTraduire : chaque {{t "texte fixe"}} est remplacé par sa traduction
// avant la lecture du gabarit (SPEC § 159). Même sortie, octet pour octet,
// que la fonction t ; mais ~3 000 appels de moins à garder en mémoire
// (mesuré : 2,5 Mio par langue) et à exécuter à chaque page.
//
// Laissés à la fonction t (rendu identique, seulement plus coûteux) :
// texte avec une barre oblique inverse (échappement Go), et, à l'intérieur
// d'une balise (attribut), un texte avec ' " + < > & (html/template les
// échappe là) ou un attribut d'adresse, de style ou de script.
func preTraduire(l i18n.Langue, texte string) string {
	var b strings.Builder
	b.Grow(len(texte))
	fait := 0 // octets de texte déjà recopiés
	for _, loc := range reTFixe.FindAllStringSubmatchIndex(texte, -1) {
		trad := i18n.Message(l, texte[loc[2]:loc[3]])
		ok := !strings.Contains(trad, `"`) // jamais de guillemet : sûr partout
		// Dans une balise (dernier « < » après le dernier « > ») : attribut.
		avant := texte[:loc[0]]
		if lt := strings.LastIndexByte(avant, '<'); ok && lt > strings.LastIndexByte(avant, '>') {
			ok = !strings.ContainsAny(trad, "'+<>&") && !reAttrSensible.MatchString(avant[lt:])
		}
		if !ok {
			continue // laissé à la fonction t
		}
		b.WriteString(texte[fait:loc[0]])
		b.WriteString(echapperTexte.Replace(trad))
		fait = loc[1]
	}
	b.WriteString(texte[fait:])
	return b.String()
}

// reTFixe : {{t "texte"}} écrit tel quel (sans variable ni tiret).
var reTFixe = regexp.MustCompile(`\{\{t "([^"\\]*)"\}\}`)

// reAttrSensible : on est dans la valeur d'un attribut où html/template
// échappe autrement (adresse, style, script).
var reAttrSensible = regexp.MustCompile(`(?i)(?:href|src|action|formaction|style|on[a-z]+)\s*=\s*["']?[^"']*$`)

// compteurAlertes : nombre d'alertes actives visibles et couleur du
// compteur du menu, celle de la plus grave (SPEC § 208). Les alertes
// prises en charge ne comptent pas (retour du 13/12, SPEC § 218) : comme
// la page Alertes (« À traiter »).
// Celles qui ne sont que la conséquence d'une autre (machine muette, parent
// en panne) non plus : la page les range dans un bloc replié (raison : pourquoi
// l'alerte est en sourdine, "" sinon).
// Ce nombre sert aussi à la pastille de l'icône et au titre de l'onglet.
func compteurAlertes(as []alertes.Alerte, voit func(string) bool, prises map[int64]infoPrise, raison func(*alertes.Alerte) string) (n int, classe string) {
	for i := range as {
		a := &as[i]
		if a.Etat != "active" || !voit(a.Machine()) {
			continue
		}
		if _, prise := prises[a.ID]; prise || sourdineMasque(raison(a)) {
			continue
		}
		n++
		if g := classeGraviteCompteur(a.Gravite); n == 1 || rangClasseCompteur(g) < rangClasseCompteur(classe) {
			classe = g
		}
	}
	return n, classe
}

// classeGraviteCompteur : couleur du compteur « Alertes » du menu pour une
// gravité (retour du 12/12, SPEC § 208) : rouge pour une critique, orange
// pour un avertissement, bleu pour une info. Avant : toujours rouge.
func classeGraviteCompteur(g string) string {
	switch g {
	case alertes.Critique:
		return ""
	case alertes.Avertissement:
		return "attention"
	}
	return "info"
}

// rangClasseCompteur : 0 = la plus grave.
func rangClasseCompteur(c string) int {
	switch c {
	case "":
		return 0
	case "attention":
		return 1
	}
	return 2
}

// nomFichier : dernier morceau d'un chemin de fichier ; un nom sans « / »
// (domaine, sonde) reste tel quel.
func nomFichier(s string) string {
	if i := strings.LastIndexByte(s, '/'); i >= 0 && i < len(s)-1 {
		return s[i+1:]
	}
	return s
}

// premiereLigne : première ligne non vide d'un texte, coupée à 80
// caractères (« … » ajouté).
func premiereLigne(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			if r := []rune(l); len(r) > 80 {
				return string(r[:79]) + "…"
			}
			return l
		}
	}
	return ""
}

func moisAnnee(t time.Time) string {
	mois := [...]string{"janvier", "février", "mars", "avril", "mai", "juin", "juillet", "août", "septembre", "octobre", "novembre", "décembre"}
	return mois[t.Month()-1] + " " + strconv.Itoa(t.Year())
}

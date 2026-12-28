// SPDX-License-Identifier: GPL-3.0-or-later

package cyber

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	"mirador-stack/internal/server/alertes"
)

// Traces de piratage envoyées par l'assistant root (SPEC § 512).

// MetriqueTrace : écrite par le serveur pour les règles TraceDePiratage et
// ProgrammeEfface, sans les points marqués « C'est voulu ».
const MetriqueTrace = "mirador_cyber_trace"

// Genres de traces.
const (
	TraceTmp     = "tmp"     // programme lancé depuis un dossier où tout le monde écrit
	TraceMemoire = "memoire" // programme sans fichier
	TraceEfface  = "efface"  // son fichier a disparu
	TracePreload = "preload" // bibliothèque forcée
	TraceRoot    = "root"    // deuxième compte root
	TraceSuid    = "suid"    // fichier SUID à un endroit inattendu
)

// PhrasesTrace : une phrase par genre, suivie de l'objet.
var PhrasesTrace = map[string]string{
	TraceTmp:     "Programme lancé depuis un dossier temporaire : ",
	TraceMemoire: "Programme sans fichier, en mémoire seulement : ",
	TraceEfface:  "Programme en marche dont le fichier a disparu : ",
	TracePreload: "Bibliothèque forcée dans tous les programmes : ",
	TraceRoot:    "Autre compte avec les droits de root : ",
	TraceSuid:    "Fichier donnant les droits root, à un endroit inattendu : ",
}

// GenresTraces : du plus grave au moins grave.
var GenresTraces = []string{TraceTmp, TraceMemoire, TracePreload, TraceRoot, TraceSuid, TraceEfface}

// Trace : une chose à regarder sur une machine.
type Trace struct {
	Machine, Genre, Objet string
	Conteneur, Compte     string // programmes seulement
	N                     int    // programmes
}

// reNombreLong : numéro tiré au sort dans un nom (« /tmp/go-build123456/… ») ;
// reAppImage : dossier d'une application AppImage, différent à chaque lancement.
var (
	reNombreLong = regexp.MustCompile(`\d{4,}`)
	reAppImage   = regexp.MustCompile(`/\.mount_[^/]+`)
)

// Cle : point de Cybersécurité (« C'est voulu »). Le même programme relancé
// garde sa clé, même si son chemin contient un numéro tiré au sort.
func (t Trace) Cle() string {
	o := reNombreLong.ReplaceAllString(reAppImage.ReplaceAllString(t.Objet, "/.mount_*"), "#")
	if t.Conteneur != "" {
		o = t.Conteneur + ":" + o
	}
	return "trace|" + t.Machine + "|" + t.Genre + "|" + o
}

// Detail : phrase de l'alerte, en français.
func (t Trace) Detail() string {
	s := PhrasesTrace[t.Genre] + t.Objet
	if t.Conteneur != "" {
		s += " (" + t.Conteneur + ")"
	}
	return s
}

// lieuxSuid : endroits où les paquets posent leurs fichiers SUID.
var lieuxSuid = []string{"/usr/", "/bin/", "/sbin/", "/opt/"}

// Traces : quatre lectures ; une machine muette depuis cinq minutes n.en donne
// plus. lire : lecture instantanée.
func Traces(lire func(expr string) []alertes.Echantillon) (out []Trace) {
	ajouter := func(t Trace) {
		if t.Machine != "" && t.Objet != "" && PhrasesTrace[t.Genre] != "" {
			out = append(out, t)
		}
	}
	for _, e := range lire(`max by (instance, motif, chemin, conteneur, compte) (mirador_programme_suspect)`) {
		x := e.Etiquettes
		ajouter(Trace{Machine: x.Get("instance"), Genre: x.Get("motif"), Objet: x.Get("chemin"), Conteneur: x.Get("conteneur"), Compte: x.Get("compte"), N: int(e.Valeur)})
	}
	for _, e := range lire(`max by (instance, fichier) (mirador_bibliotheque_forcee)`) {
		ajouter(Trace{Machine: e.Etiquettes.Get("instance"), Genre: TracePreload, Objet: e.Etiquettes.Get("fichier")})
	}
	for _, e := range lire(`max by (instance, compte) (mirador_compte_root_en_plus)`) {
		ajouter(Trace{Machine: e.Etiquettes.Get("instance"), Genre: TraceRoot, Objet: e.Etiquettes.Get("compte")})
	}
	for _, e := range lire(`max by (instance, fichier) (mirador_fichier_suid{dossier!~"/usr/.*|/bin|/sbin|/opt"})`) {
		f := e.Etiquettes.Get("fichier")
		if !slices.ContainsFunc(lieuxSuid, func(p string) bool { return strings.HasPrefix(f, p) }) {
			ajouter(Trace{Machine: e.Etiquettes.Get("instance"), Genre: TraceSuid, Objet: f})
		}
	}
	slices.SortFunc(out, func(a, b Trace) int {
		return cmp.Or(cmp.Compare(a.Machine, b.Machine), cmp.Compare(slices.Index(GenresTraces, a.Genre), slices.Index(GenresTraces, b.Genre)),
			cmp.Compare(a.Objet, b.Objet), cmp.Compare(a.Conteneur, b.Conteneur), cmp.Compare(a.Compte, b.Compte))
	})
	return out
}

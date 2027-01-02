// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"database/sql"
	"strconv"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/cyber"
	"mirador-stack/internal/server/heuresure"
)

// Traces de piratage (SPEC § 512) : un point par chose vue, avec quoi
// regarder. Rien n'est arrêté ni effacé par mirador.

var (
	titresTraces = map[string]string{
		cyber.TraceTmp:     "Programmes lancés depuis un dossier temporaire",
		cyber.TraceMemoire: "Programmes sans fichier, en mémoire seulement",
		cyber.TracePreload: "Bibliothèque forcée dans tous les programmes",
		cyber.TraceRoot:    "Autre compte avec les droits de root",
		cyber.TraceSuid:    "Fichiers donnant les droits root, à un endroit inattendu",
		cyber.TraceEfface:  "Programmes en marche dont le fichier a disparu",
	}
	aidesTraces = map[string]string{
		cyber.TraceTmp: "Tout le monde peut écrire dans /tmp, /var/tmp et /dev/shm : c'est là qu'un pirate dépose ses programmes. " +
			"Regarder qui l'a lancé (« ps -ef », « systemctl status PID »), et ce que c'est. Un outil de développement ou une AppImage le font aussi : « C'est voulu ».",
		cyber.TraceMemoire: "Un programme normal a un fichier sur le disque. Sans fichier, il cherche souvent à ne pas laisser de trace. " +
			"Regarder qui l'a lancé (« ps -ef ») et ses connexions (« ss -tp ») avant de l'arrêter.",
		cyber.TracePreload: "Écrite dans /etc/ld.so.preload, elle est chargée par chaque programme : un rootkit s'en sert pour cacher des fichiers et des programmes. " +
			"Si vous ne l'avez pas mise : regarder d'où elle vient (« dpkg -S » ou « rpm -qf »), et repartir d'une sauvegarde saine.",
		cyber.TraceRoot: "Un compte de numéro 0 est root, quel que soit son nom. Si ce n'est pas vous : « passwd -l compte », puis chercher comment il est arrivé là.",
		cyber.TraceSuid: "Lancé par n'importe qui, ce fichier s'exécute en root. Dans un dossier personnel ou temporaire, c'est souvent une porte laissée ouverte. " +
			"Vérifier ce que c'est (« ls -l », « file »), puis « chmod u-s fichier ».",
		cyber.TraceEfface: "Le programme tourne encore, mais son fichier n'existe plus. Souvent une mise à jour qui l'a déplacé : le redémarrer suffit. " +
			"Sinon : quelqu'un a effacé le fichier après l'avoir lancé.",
	}
)

func (c *Console) tracesCyber(ctx context.Context, t time.Time) (out []groupeCyber) {
	par := map[string]int{}
	for _, g := range cyber.GenresTraces {
		gravite := "erreur"
		if g == cyber.TraceEfface {
			gravite = "attention"
		}
		par[g] = len(out)
		out = append(out, groupeCyber{Gravite: gravite, Titre: titresTraces[g], Aide: aidesTraces[g]})
	}
	vus := map[string]bool{}
	for _, x := range cyber.Traces(func(expr string) []alertes.Echantillon { return c.lireCyber(ctx, "traces", expr, t) }) {
		cle := x.Cle()
		if vus[cle] {
			continue // même programme, autre compte ou autre numéro
		}
		vus[cle] = true
		l := ligneCyber{Machine: x.Machine, Objet: x.Objet, Lien: lienMachine(x.Machine), Voir: "Voir la machine", entiere: cle, Cle: coupeCle(cle)}
		if x.Conteneur != "" {
			l.Raisons = append(l.Raisons, raisonCyber{"conteneur", x.Conteneur})
		} else if x.Compte != "" {
			l.Raisons = append(l.Raisons, raisonCyber{"compte", x.Compte})
		}
		if x.N > 1 {
			l.Raisons = append(l.Raisons, raisonCyber{"programmes", strconv.Itoa(x.N)})
		}
		g := &out[par[x.Genre]]
		g.Lignes = append(g.Lignes, l)
	}
	// Service installé il y a longtemps : ses droits ne changent pas avec la
	// mise à jour automatique.
	refus := groupeCyber{Gravite: "info", Titre: "Programmes en marche pas vérifiés",
		Aide: "L'assistant root de ces machines n'a pas le droit de regarder les programmes des autres comptes : relancer la commande d'installation de l'agent (page Agents)."}
	// Quelques refus sont normaux (programmes protégés par le noyau).
	for _, e := range c.lireCyber(ctx, "traces", `max by (instance) (mirador_programmes_refus) > 20`, t) {
		if m := e.Etiquettes.Get("instance"); m != "" {
			refus.Lignes = append(refus.Lignes, ligneCyber{Cle: "trace-refus|" + m, Machine: m, Lien: "/settings/agents", Voir: "Agents"})
		}
	}
	return append(out, refus, c.suidPasCherches(ctx, t))
}

// suidPasCherches : endroits où la recherche de fichiers SUID n'a pas pu être
// faite. Un partage réseau n'est pas dit : c'est au serveur du partage de le faire.
func (c *Console) suidPasCherches(ctx context.Context, t time.Time) groupeCyber {
	g := groupeCyber{Gravite: "info", Titre: "Dossiers où les droits root ne sont pas cherchés",
		Aide: "Plus de 300 000 fichiers, disque trop lent ou dossier illisible : un nouveau fichier qui donne les droits root n'y serait pas vu. Pour vérifier à la main : « find /home -xdev -perm -4000 -user root »."}
	raisons := map[string]string{"trop": "trop de fichiers", "lent": "disque trop lent", "illisible": "pas lisible"}
	for _, e := range c.lireCyber(ctx, "traces", `max by (instance, dossier, raison) (mirador_suid_ecarte{raison=~"trop|lent|illisible"})`, t) {
		m, d := e.Etiquettes.Get("instance"), e.Etiquettes.Get("dossier")
		if m != "" && d != "" {
			g.Lignes = append(g.Lignes, ligneCyber{Cle: "suid-ecarte|" + m + "|" + d, Machine: m, Objet: d, Texte: raisons[e.Etiquettes.Get("raison")], Lien: lienMachine(m), Voir: "Voir la machine"})
		}
	}
	return g
}

// TracesAcceptees : traces marquées « C'est voulu », pour ne pas alerter. Comme
// dans la page, y compris après un renommage de la machine (SPEC § 625).
func TracesAcceptees(ctx context.Context, db *sql.DB) (func(cyber.Trace) bool, error) {
	var l []pointAccepte
	_, err := lireJSONReglage(ctx, db, cleCyberAcceptes, &l)
	l = encoreAcceptes(l, heuresure.Maintenant())
	m := clesAcceptees(l)
	return func(x cyber.Trace) bool {
		cle := x.Cle()
		return m[coupeCle(cle)] || accepteAvant(l, ligneCyber{Machine: x.Machine, entiere: cle})
	}, err
}

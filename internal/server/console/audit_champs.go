// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/modeles"
)

// Journal d'audit en clair (SPEC § 565) : les noms des champs enregistrés
// (« gravite », « expr ») et leurs valeurs codées (« warning », « true »)
// sont montrés avec les mots de l'interface. La base et l'export CSV gardent
// les valeurs d'origine.

// champsAudit : nom affiché d'un champ. Un champ absent d'ici est montré tel
// qu'il est enregistré.
var champsAudit = map[string]string{
	"nom": "Nom", "groupe": "Groupe", "titre": "Titre", "description": "Description", "note": "Note", "motif": "Motif",
	"active": "Active", "actif": "Actif", "origine": "Origine", "site": "Site", "type": "Type",
	// Règles d'alerte : les mots du formulaire.
	"expr": "Expression", "gravite": "Gravité", "intervalle": "Évaluée toutes les", "pour": "Pendant au moins",
	"garder": "Garder active encore", "marge_retour": "Marge de retour", "resume": "Résumé", "etiquettes": "Étiquettes ajoutées",
	"procedure": "Que faire ?", "absence": "Si les données disparaissent", "absence_apres": "Au bout de",
	// Machines, comptes, tâches.
	"env": "Environnement", "role": "Rôle", "affiché": "Nom affiché", "période": "Période", "marge": "Marge", "sauvegarde": "Sauvegarde",
	"sites": "Sites", "types": "Types", "groupes": "Groupes",
	// Sondes et applications.
	"cible": "Cible", "depuis": "Faite depuis", "lente": "Lente au-delà de", "code": "Code attendu", "contenu": "Texte attendu",
	"contenu_interdit": "Texte interdit", "non_verifie": "Certificat non vérifié", "champ_json": "Champ JSON", "valeur_json": "Valeur attendue",
	"certificat": "Alerte avant la fin du certificat (jours)", "question": "Nom demandé", "machine": "Machine", "pause": "En pause", "composants": "Éléments",
	// Configuration des agents.
	"intervalle_lent": "Relevé lent toutes les", "exclure_montages": "Montages exclus", "exclure_types_fs": "Systèmes de fichiers exclus",
	"exclure_disques": "Disques exclus", "exclure_interfaces": "Interfaces exclues", "systemd": "Services systemd", "systemd_ignorer": "Services ignorés",
	"systemd_surveiller": "Services surveillés", "mises_a_jour": "Mises à jour système", "docker": "Docker", "logs_docker": "Logs des conteneurs",
	"docker_metriques": "Mesures des conteneurs", "trafic_web": "Trafic web", "temperatures": "Températures", "ventilateurs": "Ventilateurs",
	"zfs": "Pools ZFS", "mdraid": "RAID logiciel", "envoyer_pare_feu": "Détail du pare-feu", "envoyer_smart": "Détail des disques (SMART)",
	"envoyer_certificats": "Détail des certificats", "ignorer_disques": "Disques ignorés", "ignorer_interfaces": "Interfaces ignorées",
	"ignorer_montages": "Montages ignorés", "certificats_ajout": "Certificats en plus", "certificats_ignorer": "Certificats ignorés",
	"fichiers_surveilles": "Fichiers surveillés", "metriques": "Mesures", "journal": "Journaux système", "logs_debit": "Logs par seconde au plus",
	"logs_rafale": "Rafale de logs permise", "logs_bruit": "Logs écartés", "masquage": "Masquage des logs", "masquage_perso": "Masquage personnalisé",
	"pare_feu": "Pare-feu", "smart": "Disques (SMART)", "certificats": "Certificats", "securite": "Fichiers sensibles", "checks": "Services vérifiés",
	"niveau_log": "Niveau des logs de l'agent", "tampon_logs": "File d'attente des logs", "tampon_metriques": "File d'attente des mesures",
	// Conservation et fenêtre de mise à jour.
	"brut": "Mesures détaillées", "agrege": "Mesures résumées", "logs": "Logs", "audit": "Journal d'audit", "historique": "Historique",
	"max_brut": "Taille des mesures détaillées", "max_agrege": "Taille des mesures résumées", "max_logs": "Taille des logs",
	"debut": "Début", "fin": "Fin", "fuseau": "Fuseau",
	// Réglages de sécurité.
	"inactivite": "Déconnexion sans activité", "duree_max": "Durée d'une session", "echecs": "Essais permis", "verrou": "Blocage après trop d'essais",
	"ips": "Adresses autorisées", "mode_admin": "Durée du mode administration",
}

// gravitesAudit : valeur affichée d'une gravité.
var gravitesAudit = map[string]string{alertes.Critique: "Critique", alertes.Avertissement: "Avertissement", "info": "Info"}

// absencesAudit : choix « si les données disparaissent ».
var absencesAudit = map[string]string{"fermer": "Fermer l'alerte", "ouvrir": "Ouvrir une alerte"}

// champAuditL : nom d'un champ dans la langue ; « etiquettes.equipe » donne
// « Étiquettes ajoutées › equipe ».
func champAuditL(l i18n.Langue, cle string) string {
	debut, reste, _ := strings.Cut(cle, ".")
	titre, ok := champsAudit[debut]
	if !ok {
		if p := parametreModele(cle); p != nil {
			return titreParametreL(l, p.Titre)
		}
		return cle
	}
	if reste != "" {
		return i18n.T(l, titre) + " › " + reste
	}
	return i18n.T(l, titre)
}

// valeurChampL : valeur codée d'un champ connu, dans la langue ; toute autre
// valeur est rendue par valeurAuditL.
func valeurChampL(l i18n.Langue, cle, v string) string {
	if v == "" {
		return ""
	}
	switch cle {
	case "gravite":
		if t, ok := gravitesAudit[v]; ok {
			return i18n.T(l, t)
		}
	case "absence":
		if t, ok := absencesAudit[v]; ok {
			return i18n.T(l, t)
		}
	case "role":
		if t, ok := rolesAudit[v]; ok {
			return i18n.T(l, t)
		}
	}
	if champsAudit[cle] != "" {
		return jourAudit(valeurAuditL(l, v))
	}
	if p := parametreModele(cle); p != nil {
		return strings.TrimSpace(i18n.Valeur(l, strings.ReplaceAll(v, ".", ",")) + " " + i18n.T(l, p.Unite))
	}
	return jourAudit(valeurAuditL(l, v))
}

// rolesAudit : rôle d'un compte.
var rolesAudit = map[string]string{"admin": "Administrateur", "lecture": "Lecture"}

// titreParametreL : « Température d'un capteur : alerte au-dessus de » →
// « Température d'un capteur (alerte au-dessus de) », avant « : 70 °C ».
func titreParametreL(l i18n.Langue, titre string) string {
	t := i18n.T(l, titre)
	if a, b, ok := strings.Cut(t, ": "); ok {
		return strings.TrimSpace(a) + " (" + b + ")"
	}
	return t
}

// objetAuditL : ce que vise une action, avec les mots de l'interface.
func objetAuditL(l i18n.Langue, action, objet string) string {
	switch {
	case objet == "":
	case strings.HasPrefix(action, "regle"):
		return i18n.T(l, libelleRegle(objet))
	case strings.HasPrefix(action, "modele_"):
		// « groupe:lan linux » → « Linux (groupe:lan) » ; « linux » → « Linux ».
		portee, nom := "", objet
		if i := strings.LastIndex(objet, " "); i > 0 {
			portee, nom = objet[:i], objet[i+1:]
		}
		m := modeles.Trouver(nom)
		if m == nil {
			return objet
		}
		if portee == "" {
			return i18n.T(l, m.Titre)
		}
		if portee == modeles.PorteeParc {
			portee = i18n.T(l, "tout le parc")
		}
		return i18n.T(l, m.Titre) + " (" + portee + ")"
	case action == "objectif_disponibilite" || action == "etiquettes":
		// Élément : « m: » machine, « c: » conteneur, « s: » sonde, « v: » VM.
		if len(objet) > 2 && objet[1] == ':' && strings.Contains("mcsv", objet[:1]) {
			return objet[2:]
		}
	}
	return objet
}

// champsTus : champs d'une règle qui répètent la phrase (« nom ») ou qui ne
// disent rien de plus (« origine »).
func champsTus(l ligneAudit) []string {
	if l.Action == "regle" {
		return []string{"nom", "origine"}
	}
	return nil
}

// reglesNommees : règles dont le nom affiché contient la recherche (« pool
// zfs » trouve PoolZfsDegrade) ; 200 au plus.
func (c *Console) reglesNommees(q *req, cherche string) []string {
	if cherche = strings.ToLower(cherche); cherche == "" {
		return nil
	}
	rs, err := alertes.ListerRegles(q.r.Context(), c.db)
	if err != nil {
		return nil // la recherche garde les noms techniques
	}
	var noms []string
	for _, r := range rs {
		if len(noms) < 200 && strings.Contains(strings.ToLower(q.T(libelleRegle(r.Nom))), cherche) {
			noms = append(noms, r.Nom)
		}
	}
	return noms
}

// actionPrecise : une règle « créée ou modifiée » est dite créée, modifiée,
// activée ou désactivée d'après ce qui a changé.
func actionPrecise(l ligneAudit) string {
	if l.Action != "regle" || l.Apres == "" || l.Apres == masqueAudit {
		return l.Action
	}
	if l.Avant == "" {
		return "regle_creee"
	}
	if ch := clesChangees(l.Avant, l.Apres); len(ch) == 1 && ch[0].Cle == "active" {
		if ch[0].Apres == "oui" {
			return "regle_activee"
		}
		return "regle_desactivee"
	}
	return "regle_modifiee"
}

// jsonEtale : jsonLisible, un champ par ligne (« Détail » du journal).
func jsonEtale(s string) string {
	s = notesLisibles(s)
	var b bytes.Buffer
	if json.Indent(&b, []byte(s), "", "  ") != nil {
		return jsonLisible(s)
	}
	return jsonLisible(b.String())
}

// noteJSON : le champ « note » d'une règle dans un texte JSON.
var noteJSON = regexp.MustCompile(`"note": ?"(?:[^"\\]|\\.)*"`)

// notesLisibles : les notes de règles sans leurs renvois internes (« SPEC § »),
// comme sur la page de la règle (SPEC § 571). Affichage seulement : la base et
// l'export CSV gardent le texte enregistré.
func notesLisibles(s string) string {
	if !strings.Contains(s, `"note"`) {
		return s
	}
	return noteJSON.ReplaceAllStringFunc(s, func(m string) string {
		i := strings.IndexByte(m[len(`"note"`):], '"') + len(`"note"`) + 1
		return m[:i] + alertes.NoteLisible(m[i:len(m)-1]) + `"`
	})
}

// jsonLisible : texte JSON où « < », « > » et « & » ne sont plus écrits en
// code (\u003c…). Le reste du texte ne change pas, et un texte qui n'est pas
// du JSON non plus. Affiché ou exporté seulement : la base n'est pas touchée.
func jsonLisible(s string) string {
	if !strings.HasPrefix(s, "{") && !strings.HasPrefix(s, "[") || !strings.Contains(s, `\u00`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		if i+6 <= len(s) {
			if c, ok := map[string]byte{`\u003c`: '<', `\u003e`: '>', `\u0026`: '&'}[strings.ToLower(s[i:i+6])]; ok {
				b.WriteByte(c)
				i += 5
				continue
			}
		}
		b.WriteString(s[i : i+2]) // autre code (« \" », « \\ ») : gardé entier
		i++
	}
	return b.String()
}

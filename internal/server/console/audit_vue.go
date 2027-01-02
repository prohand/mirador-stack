// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/texte"
)

// Journal d'audit lisible (SPEC § 28, maquette validée le 15/11) : actions
// en français rangées par catégorie, seulement ce qui a changé, lignes
// groupées par jour, filtres (catégorie, qui, période, recherche, actions
// automatiques, sensibles), liens vers les objets, export CSV.

// categorieAudit : une catégorie et les débuts de codes d'action qu'elle
// regroupe (filtre SQL : action LIKE 'début%').
type categorieAudit struct {
	Cle, Titre string
	Prefixes   []string
}

var categoriesAudit = []categorieAudit{
	{"securite", "Sécurité", []string{"reglages_securite", "confirmer", "annuler_non_confirme", "mode_admin", "session", "adresses"}},
	{"comptes", "Comptes", []string{"utilisateur", "compte", "passkey", "code_secours"}},
	{"machines", "Machines", []string{"machine", "equipement", "approuvee", "en_attente", "enrolement", "jeton", "token", "config", "surveillance", "collecteur", "certificat_syslog", "certsyslog", "agent", "renomm", "supprim"}},
	{"modeles", "Modèles", []string{"modele"}},
	{"regles", "Règles", []string{"regle", "reglages_vmalert"}}, // reglages_vmalert : anciennes lignes (SPEC § 161)
	{"alertes", "Alertes", []string{"silence", "maintenance", "inhibition", "dependance", "acquittement"}},
	{"notif", "Notifications", []string{"reglages_notifications", "olvid", "canal", "notif"}},
	{"maj", "Mises à jour", []string{"cles_publiques", "nouvelle_cle", "depot_versions", "version", "maj_"}},
	{"reglages", "Réglages", []string{"reglages", "conservation", "sites_types", "sauvegarde", "interface", "export", "import", "audit_purge", "geoip"}},
}

// autresAudit : ce qu'aucune catégorie ne regroupe.
var autresAudit = categorieAudit{Cle: "autres", Titre: "Autres"}

// condition : les actions de cette catégorie, comme categorieDe les range
// (« reglages_securite » est dans Sécurité, pas dans Réglages).
func (c categorieAudit) condition() (string, []any) {
	var ou []string
	var args []any
	commence := func(p string) string {
		args = append(args, echapperLike(p)+"%")
		return `action LIKE ? ESCAPE '\'`
	}
	if c.Cle == autresAudit.Cle {
		for _, x := range categoriesAudit {
			for _, p := range x.Prefixes {
				ou = append(ou, commence(p))
			}
		}
		return "NOT (" + strings.Join(ou, " OR ") + ")", args
	}
	for _, p := range c.Prefixes {
		cond := commence(p)
		for _, x := range categoriesAudit {
			for _, long := range x.Prefixes {
				if x.Cle != c.Cle && strings.HasPrefix(long, p) {
					cond += " AND NOT " + commence(long)
				}
			}
		}
		ou = append(ou, cond)
	}
	return "(" + strings.Join(ou, " OR ") + ")", args
}

// categorieDe : catégorie d'un code d'action (préfixe le plus long).
func categorieDe(action string) categorieAudit {
	meilleur, long := autresAudit, 0
	for _, c := range categoriesAudit {
		for _, p := range c.Prefixes {
			if strings.HasPrefix(action, p) && len(p) > long {
				meilleur, long = c, len(p)
			}
		}
	}
	return meilleur
}

// actionsSensibles : codes d'action (début) signalés « sensible ».
var actionsSensibles = []string{"reglages_securite", "confirmer", "annuler_non_confirme", "mode_admin", "utilisateur", "passkey",
	"code_secours", "cles_publiques", "nouvelle_cle", "depot_versions", "token_manuel", "export_configuration", "audit_purge"}

func estSensible(action string) bool {
	for _, p := range actionsSensibles {
		if strings.HasPrefix(action, p) {
			return true
		}
	}
	return false
}

// phrasesAudit : phrase en français de chaque code connu ; %s = l'objet.
var phrasesAudit = map[string]string{ // #nosec G101 -- libellés d'actions (« token_remis »…), aucun secret
	"regle":                            "Règle « %s » créée ou modifiée",
	"regle_creee":                      "Règle « %s » créée", // ces quatre-là : voir actionPrecise
	"regle_modifiee":                   "Règle « %s » modifiée",
	"regle_activee":                    "Règle « %s » activée",
	"regle_desactivee":                 "Règle « %s » désactivée",
	"regle_supprimee":                  "Règle « %s » supprimée",
	"regle_sauf":                       "Machines exclues de la règle « %s » changées",
	"reglages_vmalert":                 "Réglages de la comparaison vmalert changés", // fonction supprimée (SPEC § 161), gardé pour l'historique
	"silence":                          "Silence n° %s posé",
	"silence_annule":                   "Silence n° %s annulé",
	"domaine_note":                     "Note du domaine %s modifiée",
	"maintenance":                      "Maintenance n° %s créée",
	"inhibition":                       "Règle de silence n° %s créée",
	"dependance":                       "Dépendance n° %s créée",
	"acquittement":                     "Alerte n° %s prise en charge",
	"utilisateur_creer":                "Compte %s créé",
	"utilisateur_2fa":                  "Double authentification du compte %s créée ou changée",
	"utilisateur_codes_secours":        "Codes de secours du compte %s recréés",
	"utilisateur_code_secours_utilise": "Code de secours utilisé pour le compte %s",
	"utilisateur_passkey_ajoutee":      "Passkey ajoutée au compte %s",
	"utilisateur_passkey_supprimee":    "Passkey supprimée du compte %s",
	"reglages_securite":                "Réglages de sécurité de l'interface changés",
	"confirmer":                        "Changement %s confirmé",
	"annuler_non_confirme":             "Changement %s annulé (pas confirmé à temps)",
	"reglages_notifications":           "Réglages des notifications changés",
	"olvid_installer":                  "Daemon Olvid installé ou relié",
	"reglages_interface":               "Réglages de l'interface changés",
	"reglages_sauvegarde":              "Réglages des sauvegardes changés",
	"conservation_reduction_appliquee": "Réduction de la conservation appliquée",
	"conservation_reduction_annulee":   "Réduction de la conservation annulée",
	"sites_types":                      "Listes des sites, types et groupes changées",
	"export_configuration":             "Configuration exportée",
	"export_schema":                    "Schéma réseau exporté (%s)",
	"audit_purge":                      "Ancien journal d'audit purgé",
	"cles_publiques":                   "Clés publiques de signature changées",
	"nouvelle_cle":                     "Nouvelle clé de signature changée",
	"depot_versions":                   "Dépôt des versions changé",
	"version_cible":                    "Version cible des agents : %s",
	"version_publiee":                  "Version %s publiée",
	"version_supprimee":                "Version %s supprimée",
	"versions_gardees":                 "Nombre de versions gardées changé",
	"maj_fenetre":                      "Fenêtre de mise à jour changée",
	"maj_forcee":                       "Mise à jour demandée maintenant",
	"config_agent":                     "Configuration des agents changée (%s)",
	"jeton_cree":                       "Jeton d'enrôlement créé",
	"token_manuel":                     "Jeton d'une machine créé à la main (%s)",
	"token_renouvele":                  "Jeton de %s renouvelé automatiquement",
	"token_remis":                      "Jeton remis à la machine %s",
	"enrolement_demande":               "Demande d'enrôlement de %s",
	"equipement_cree":                  "Équipement %s créé",
	"equipement_rattache":              "Équipement %s rattaché à un collecteur",
	"equipement_detache":               "Équipement %s détaché de son collecteur",
	"certificat_syslog_demande":        "Certificat syslog redemandé (%s)",
	"certsyslog_reglages":              "Réglages du certificat syslog changés (%s)",
	"modele_perso":                     "Modèle personnel %s enregistré",
	"modele_perso_supprime":            "Modèle personnel %s supprimé",
	"modele_services":                  "Services attendus du modèle %s changés",
	"modele_actif":                     "Modèle appliqué : %s",
	"modele_seuils":                    "Seuils changés : %s",
	"modele_ignore":                    "Modèle laissé de côté : %s",
	"modele_retire":                    "Modèle retiré : %s",
	"modeles_auto":                     "Application automatique des modèles changée",
	"approuvee":                        "Machine %s approuvée",
	"machine_notes":                    "Notes de la machine %s modifiées",
	"sauvegarde_lieu":                  "Endroit d'une sauvegarde réglé (%s)",
	"machine_carnet":                   "Intervention notée au carnet de %s",
	"echeance_perso":                   "Échéance écrite : %s",
	"echeance_perso_retiree":           "Échéance retirée : %s",
	"machine_reprise":                  "Étape de reprise de %s choisie",
	"reprise_telechargee":              "Dossier de reprise téléchargé",
	"reprise_consignes":                "Consignes du dossier de reprise changées",
	"machine_carnet_retire":            "Ligne retirée du carnet de %s",
	"tache_modifiee":                   "Tâche %s modifiée",
	"en_attente":                       "Machine %s remise en attente",
	// Suite (SPEC § 566) : ces codes étaient montrés tels quels.
	"silence_modifie":                 "Silence n° %s modifié",
	"maintenance_modifiee":            "Maintenance n° %s modifiée",
	"maintenances_supprime":           "Maintenance n° %s supprimée",
	"inhibition_modifiee":             "Règle de silence n° %s modifiée",
	"inhibitions_supprime":            "Règle de silence n° %s supprimée",
	"dependance_modifiee":             "Dépendance n° %s modifiée",
	"dependances_supprime":            "Dépendance n° %s supprimée",
	"dependances_conteneurs":          "Dépendances des conteneurs changées",
	"acquittement_repris":             "Alerte n° %s de nouveau à traiter",
	"acquittement_expire":             "Prise en charge de l'alerte n° %s terminée",
	"sondes":                          "Sondes changées",
	"services":                        "Applications changées",
	"etiquettes":                      "Étiquettes de %s changées",
	"objectif_disponibilite":          "Objectif de disponibilité de %s changé",
	"machine_echeances":               "Échéances de la machine %s changées",
	"machine_empreinte":               "Empreinte de la machine %s changée",
	"approuver":                       "Machine %s approuvée",
	"refuser":                         "Machine %s refusée",
	"revoquer":                        "Jetons de la machine %s révoqués",
	"renommer":                        "Machine %s renommée",
	"jeton_revoque":                   "Jeton d'enrôlement révoqué",
	"utilisateur_supprimer":           "Compte %s supprimé",
	"utilisateur_activer":             "Compte %s activé",
	"utilisateur_desactiver":          "Compte %s désactivé",
	"utilisateur_role":                "Rôle du compte %s changé",
	"utilisateur_mot_de_passe":        "Mot de passe du compte %s changé",
	"utilisateur_perimetre":           "Machines vues par le compte %s changées",
	"utilisateur_2fa_reinitialiser":   "Double authentification du compte %s réinitialisée",
	"utilisateur_oidc_lie":            "Compte %s relié à la connexion unique",
	"utilisateur_oidc_delie":          "Compte %s détaché de la connexion unique",
	"mode_admin_ouvert":               "Mode administration ouvert",
	"sessions_fermees":                "Sessions fermées",
	"appareil_oublie":                 "Appareil de confiance oublié",
	"ssh_adresse_connue":              "Adresse SSH connue ajoutée : %s",
	"ssh_adresse_modifiee":            "Adresse SSH connue modifiée : %s",
	"ssh_adresse_retiree":             "Adresse SSH connue retirée : %s",
	"tache_creee":                     "Tâche %s créée",
	"tache_suivie":                    "Tâche %s suivie",
	"tache_retiree":                   "Tâche %s retirée du suivi",
	"tache_jeton":                     "Nouveau jeton pour la tâche %s",
	"sauvegarde_demandee":             "Sauvegarde de Mirador demandée",
	"sauvegarde_telechargee":          "Sauvegarde téléchargée (%s)",
	"sauvegarde_manuelle":             "Sauvegarde notée à la main : %s",
	"sauvegarde_ignoree":              "Sauvegarde proposée ignorée : %s",
	"sauvegarde_exclure":              "Machine %s plus signalée sans sauvegarde",
	"sauvegardes_mots":                "Mots qui reconnaissent une sauvegarde changés",
	"sauvegardes_rapport":             "Rapport des sauvegardes réglé",
	"resume_semaine":                  "Résumé de la semaine réglé",
	"essai_restauration_prevu":        "Essai de restauration prévu : %s",
	"essai_restauration_retire":       "Essai de restauration retiré : %s",
	"reglages_modules":                "Fonctions activées ou coupées",
	"reglages_ipam":                   "Réglages des adresses IP (IPAM) changés",
	"reglages_trafic_web":             "Réglages du trafic web changés",
	"reglage_oidc":                    "Réglages de la connexion unique changés",
	"conservation":                    "Durées de conservation changées",
	"conservation_reduction_demandee": "Réduction de la conservation demandée",
	"taille_parc":                     "Taille du parc changée",
	"energie_reglee":                  "Prix de l'électricité réglé : %s",
	"page_statut":                     "Page de statut changée",
	"domotique":                       "Réglages de la domotique changés",
	"domotique_refuse":                "Accès domotique refusé",
	"ipam_reseau_cree":                "Sous-réseau %s créé",
	"ipam_reseau_supprime":            "Sous-réseau %s supprimé",
	"ipam_reseau_type":                "Type du sous-réseau %s changé",
	"ipam_reseau_vlan":                "VLAN du sous-réseau %s changé",
	"ipam_dhcp_connu":                 "Serveur DHCP confirmé : %s",
	"ipam_dhcp_oublie":                "Serveur DHCP plus confirmé : %s",
	"crowdsec_bannir":                 "Bannissement demandé à CrowdSec : %s",
	"crowdsec_debannir":               "Bannissement levé dans CrowdSec : %s",
	"crowdsec_effacer":                "Alertes CrowdSec supprimées : %s",
	"crowdsec_allume":                 "CrowdSec activé dans Mirador",
	"crowdsec_eteint":                 "CrowdSec coupé dans Mirador",
	"mail_allume":                     "Messagerie activée dans Mirador",
	"mail_eteint":                     "Messagerie coupée dans Mirador",
	"mail_conservation":               "Conservation de la messagerie changée",
	"mail_envoi_refuse":               "Envoi depuis la messagerie refusé",
	"pangolin_regle":                  "Serveur Pangolin réglé : %s",
	"pangolin_retire":                 "Serveur Pangolin retiré : %s",
	"pangolin_allume":                 "Tunnels Pangolin activés dans Mirador",
	"pangolin_eteint":                 "Tunnels Pangolin coupés dans Mirador",
	"rapports_regles":                 "Boîte des rapports DMARC réglée",
	"rapports_retires":                "Boîte des rapports DMARC retirée",
	"domaines_mail":                   "Domaines à surveiller changés",
	"ports_internet":                  "Adresses testées depuis Internet changées",
	"maj_serveur_nuit":                "Mise à jour du serveur la nuit : réglage changé",
	"maj_serveur_demandee":            "Mise à jour du serveur demandée",
	"vagues_pause":                    "Mise à jour par vagues mise en pause",
	"vagues_reprise":                  "Mise à jour par vagues reprise",
	"webhook_entrant_cree":            "Webhook entrant %s créé",
	"webhook_entrant_modifie":         "Webhook entrant %s modifié",
	"webhook_entrant_supprime":        "Webhook entrant %s supprimé",
	"webhook_entrant_jeton":           "Nouveau jeton pour le webhook entrant %s",
	"webhook_entrant_machine":         "Machine d'une source reçue choisie (%s)",
	"webhook_entrant_termine":         "Alerte reçue terminée à la main (%s)",
	"webhook_refuse":                  "Webhook entrant refusé",
	"push_abonner":                    "Notifications activées sur un appareil",
	"push_retirer":                    "Notifications retirées d'un appareil",
	"cyber_accepte":                   "Point de cybersécurité accepté : %s",
	"cyber_reporte":                   "Point de cybersécurité reporté : %s",
	"cyber_remis":                     "Point de cybersécurité remis dans la liste : %s",
	"cle_ssh_nom":                     "Clé SSH nommée : %s",
	"effacer_trafic_web":              "Historique du trafic web supprimé",
	"masquer_historique_trafic_web":   "Adresses masquées dans l'historique du trafic web",
	"rapports_adresse_ecartee":        "Adresse écartée des rapports DMARC : %s",
	"rapports_adresse_comptee":        "Adresse de nouveau comptée dans les rapports DMARC : %s",
	"ipam_note":                       "Note de l'adresse %s changée",
	"ipam_nom":                        "Nom de l'adresse %s changé",
	"integration_testee":              "Intégration testée : %s",
	"crowdsec_regle":                  "Serveur CrowdSec réglé : %s",
	"crowdsec_retire":                 "Serveur CrowdSec retiré : %s",
	"essai_restauration_note":         "Essai de restauration noté : %s",
	"vagues_lancees":                  "Mise à jour par vagues lancée",
	"vagues_suivante":                 "Mise à jour par vagues : vague suivante",
	"vagues_fini":                     "Mise à jour par vagues terminée",
	"vagues_arret":                    "Mise à jour par vagues arrêtée",
	"tableau_creer":                   "Tableau de bord %s créé",
	"tableau_dupliquer":               "Tableau de bord %s copié",
	"tableau_importer":                "Tableau de bord %s importé",
	"tableau_modifier":                "Tableau de bord %s modifié",
	"tableau_supprimer":               "Tableau de bord %s supprimé",
	"tableau_installer":               "Tableau de bord %s installé",
	"tableau_retablir":                "Tableau de bord %s remis comme à l'origine",
	"renommer_site":                   "Site %s renommé",
	"renommer_type":                   "Type de machine %s renommé",
	"renommer_groupe":                 "Groupe %s renommé",
	"fusionner_site":                  "Site %s regroupé avec un autre",
	"fusionner_type":                  "Type de machine %s regroupé avec un autre",
	"fusionner_groupe":                "Groupe %s regroupé avec un autre",
	"cyber_personne_depart":           "Départ d'une personne : %s",
	"cyber_personne_retour":           "Retour d'une personne : %s",
	"cyber_personne_retirer":          "Personne retirée de la liste des départs : %s",
	"alerte_logs_ajouter":             "Alerte sur les logs %s ajoutée",
	"alerte_logs_basculer":            "Alerte sur les logs %s mise en pause ou reprise",
	"alerte_logs_modifier":            "Alerte sur les logs %s modifiée",
	"alerte_logs_supprimer":           "Alerte sur les logs %s supprimée",
	"olvid_accepter":                  "Invitation Olvid acceptée",
	"olvid_refuser":                   "Invitation Olvid refusée",
	"olvid_supprimer":                 "Invitation Olvid supprimée",
	"olvid_sas":                       "Code de vérification Olvid envoyé",
	"olvid_inviter":                   "Invitation Olvid envoyée",
}

// phraseAudit : phrase lisible ; code inconnu : code « humanisé ».
func phraseAudit(action, objet string) string { return phraseAuditL(i18n.FR, action, objet) }

// phraseAuditL : phrase lisible dans une langue (le code d'action, lui,
// n'est jamais traduit).
func phraseAuditL(l i18n.Langue, action, objet string) string {
	if p, ok := phrasesAudit[action]; ok {
		p = i18n.T(l, p)
		if strings.Contains(p, "%s") {
			objet = objetAuditL(l, action, objet) // nom en clair (SPEC § 565 et 566)
			if objet == "" {
				return strings.TrimSpace(strings.NewReplacer(" %s", "", "(%s)", "", " : %s", "", ": %s", "").Replace(p))
			}
			return fmt.Sprintf(p, objet)
		}
		return p
	}
	if nom, ok := strings.CutPrefix(action, "parefeu "); ok { // « parefeu pve1 »
		return i18n.Tf(l, "Pare-feu de %s : réglage changé", nom)
	}
	t := majusculeDebut(strings.ReplaceAll(action, "_", " "))
	t = i18n.T(l, t) // « Sondes » → « Probes » s'il est au catalogue
	if objet != "" {
		t += " — " + objet
	}
	return t
}

// changement : une valeur changée (ancienne → nouvelle).
type changement struct{ Cle, Avant, Apres string }

// clesChangees : clés changées entre deux documents JSON (aplatis), sinon
// les deux textes ; 8 au plus. tus : clés laissées de côté.
func clesChangees(avant, apres string, tus ...string) []changement {
	ja, okA := aplatir(avant)
	jb, okB := aplatir(apres)
	var out []changement
	switch {
	case okA && okB, okA && apres == "", avant == "" && okB:
		cles := map[string]bool{}
		for k := range ja {
			cles[k] = true
		}
		for k := range jb {
			cles[k] = true
		}
		var tri []string
		for k := range cles {
			if ja[k] != jb[k] && !slices.Contains(tus, k) {
				tri = append(tri, k)
			}
		}
		sort.Strings(tri)
		for _, k := range tri {
			out = append(out, changement{Cle: k, Avant: court(ja[k]), Apres: court(jb[k])})
		}
	case avant != apres:
		out = append(out, changement{Avant: court(resumeJSON(avant)), Apres: court(resumeJSON(apres))})
	}
	if len(out) > 8 {
		out = append(out[:8], changement{Cle: "…", Apres: fmt.Sprintf("%d autres", len(out)-8)})
	}
	return out
}

// resumeJSON : liste JSON en texte court (« cron.service, ssh.service », ou
// « 3 éléments » pour une liste d'objets) ; « null » → rien ; autre texte
// inchangé (audit lisible, SPEC § 75).
func resumeJSON(s string) string {
	t := strings.TrimSpace(s)
	if t == "null" {
		return ""
	}
	if !strings.HasPrefix(t, "[") {
		return s
	}
	var l []any
	if json.Unmarshal([]byte(t), &l) != nil {
		return s
	}
	if r, ok := aplatir(`{"l":` + t + `}`); ok {
		return r["l"]
	}
	return s
}

// aplatir : document JSON objet → clés « a.b » et valeurs en texte.
func aplatir(s string) (map[string]string, bool) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "{") {
		return nil, false
	}
	var v map[string]any
	if json.Unmarshal([]byte(s), &v) != nil {
		return nil, false
	}
	out := map[string]string{}
	var marcher func(p string, x any)
	marcher = func(p string, x any) {
		switch t := x.(type) {
		case map[string]any:
			for k, y := range t {
				if p != "" {
					k = p + "." + k
				}
				marcher(k, y)
			}
		case nil:
		case string:
			out[p] = t
		case bool:
			out[p] = "non"
			if t {
				out[p] = "oui"
			}
		case []any:
			// Liste : textes à la suite ; objets comptés (au lieu du JSON brut).
			var mots []string
			for _, y := range t {
				if s, ok := y.(string); ok {
					mots = append(mots, s)
				}
			}
			switch {
			case len(t) == 0:
				out[p] = "(vide)"
			case len(mots) == len(t):
				out[p] = strings.Join(mots, ", ")
			case len(t) == 1:
				out[p] = "1 élément"
			default:
				out[p] = strconv.Itoa(len(t)) + " éléments"
			}
		default:
			b, _ := json.Marshal(t)
			out[p] = string(b)
		}
	}
	marcher("", v)
	return out, true
}

// valeurAuditL : valeurs écrites par aplatir et clesChangees (« (vide) »,
// « 3 éléments », « 40 caractères », « 2 autres ») dans la langue ; toute autre valeur (saisie
// par quelqu'un) reste telle quelle.
func valeurAuditL(l i18n.Langue, s string) string {
	if l == i18n.FR {
		return s
	}
	switch s {
	case "(vide)", "1 élément", "nouvelle 2FA", "oui", "non":
		return i18n.T(l, s)
	}
	if t, ok := strings.CutSuffix(s, " éléments"); ok {
		if n, err := strconv.Atoi(t); err == nil {
			return i18n.Tf(l, "%d éléments", n)
		}
	}
	if t, ok := strings.CutSuffix(s, " caractères"); ok { // note d'une machine
		if n, err := strconv.Atoi(t); err == nil {
			return i18n.Tf(l, "%d caractères", n)
		}
	}
	if t, ok := strings.CutSuffix(s, " autres"); ok {
		if n, err := strconv.Atoi(t); err == nil {
			return i18n.Tf(l, "%d autres", n)
		}
	}
	return s
}

func court(s string) string { return couperAudit(strings.Join(strings.Fields(s), " "), 80) }

// couperAudit : n caractères au plus.
func couperAudit(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// ligneAuditVue : une ligne prête à afficher.
type ligneAuditVue struct {
	ligneAudit
	Heure, Jour string // Jour : rempli sur la première ligne du jour
	Cat         categorieAudit
	Phrase      string
	Technique   string // nom technique d'une règle, quand la phrase le donne en clair
	Lien        string // page de l'objet
	Sensible    bool
	Changes     []changement
}

var reNomSimple = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// lienAudit : page de l'objet d'une action.
func lienAudit(action, objet string) string {
	if !reNomSimple.MatchString(objet) {
		return ""
	}
	switch {
	case strings.HasPrefix(action, "regle"):
		return "/rules/edit/" + url.PathEscape(objet)
	case strings.HasPrefix(action, "modele_perso"), action == "modele_services":
		return "/templates#" + url.PathEscape(objet)
	case strings.HasPrefix(action, "utilisateur"):
		return "/users"
	case strings.HasPrefix(action, "equipement"), action == "approuvee", action == "en_attente", action == "token_remis":
		return "/machines/" + url.PathEscape(objet)
	}
	return ""
}

type donneesAudit struct {
	Lignes     []ligneAuditVue
	Categories []categorieAudit
	Quis       []string
	F          filtreAudit
	Masquees   int // actions automatiques masquées sur la période
	Suivant    int64
	Requete    template.URL // filtres, pour « plus anciennes » et l'export (voir donneesLogs.Requete)
}

// filtreAudit : filtres de la page (paramètres d'URL).
type filtreAudit struct {
	Categorie, Qui, Periode, Recherche string
	Auto, Sensibles                    bool
	Avant                              int64
	// Reserve : compte « lecture » ; la recherche ne regarde pas le contenu
	// des actions réservées aux administrateurs (audit_reserve.go).
	Reserve bool
	// Regles : règles dont le nom affiché contient la recherche (la base ne
	// connaît que leur nom technique).
	Regles []string
}

var periodesAudit = map[string]time.Duration{"24h": 24 * time.Hour, "7j": 7 * 24 * time.Hour, "30j": 30 * 24 * time.Hour, "tout": 0}

func lireFiltreAudit(v url.Values) filtreAudit {
	f := filtreAudit{Categorie: v.Get("categorie"), Qui: v.Get("qui"), Periode: v.Get("periode"), Recherche: strings.TrimSpace(v.Get("q")),
		Auto: v.Get("auto") != "", Sensibles: v.Get("sensibles") != ""}
	if _, ok := periodesAudit[f.Periode]; !ok {
		f.Periode = "7j"
	}
	f.Recherche = couperUTF8(f.Recherche, 100)
	f.Avant, _ = strconv.ParseInt(v.Get("avant"), 10, 64)
	return f
}

func (f filtreAudit) requete() string {
	v := url.Values{}
	for k, x := range map[string]string{"categorie": f.Categorie, "qui": f.Qui, "periode": f.Periode, "q": f.Recherche} {
		if x != "" {
			v.Set(k, x)
		}
	}
	if f.Auto {
		v.Set("auto", "1")
	}
	if f.Sensibles {
		v.Set("sensibles", "1")
	}
	return v.Encode()
}

// quisAuto : auteurs des actions automatiques (masquées par défaut).
const condAuto = "(qui = 'mirador' OR qui = 'auto' OR qui LIKE 'agent%')"

// condition : clause SQL du filtre (valeurs en paramètres).
func (f filtreAudit) condition(t time.Time, avecAuto bool) (string, []any) {
	cond, args := []string{"1 = 1"}, []any{}
	ou := func(prefixes []string) {
		var p []string
		for _, x := range prefixes {
			p = append(p, "action LIKE ?")
			args = append(args, x+"%")
		}
		cond = append(cond, "("+strings.Join(p, " OR ")+")")
	}
	for _, c := range append(slices.Clone(categoriesAudit), autresAudit) {
		if c.Cle == f.Categorie {
			x, a := c.condition()
			cond, args = append(cond, x), append(args, a...)
		}
	}
	if f.Sensibles {
		ou(actionsSensibles)
	}
	if f.Qui != "" {
		cond = append(cond, "qui = ?")
		args = append(args, f.Qui)
	}
	if d := periodesAudit[f.Periode]; d > 0 {
		cond = append(cond, "le >= ?")
		args = append(args, t.Add(-d).Unix())
	}
	if f.Recherche != "" {
		// « _ » et « % » échappés (pas supprimés) : « mode_admin » doit trouver
		// l'action mode_admin.
		r := "%" + echapperLike(f.Recherche) + "%"
		contenu := `(objet LIKE ? ESCAPE '\' OR apres LIKE ? ESCAPE '\')`
		args = append(args, r, r)
		if n := len(f.Regles); n > 0 {
			contenu = "(" + contenu + " OR action LIKE 'regle%' AND objet IN (?" + strings.Repeat(", ?", n-1) + "))"
			for _, x := range f.Regles {
				args = append(args, x)
			}
		}
		if f.Reserve {
			contenu = "(NOT " + condAuditReserve + " AND " + contenu + ")"
		}
		cond = append(cond, "("+contenu+` OR action LIKE ? ESCAPE '\' OR qui LIKE ? ESCAPE '\')`)
		args = append(args, r, r)
	}
	if !f.Auto && !avecAuto {
		cond = append(cond, "NOT "+condAuto)
	}
	if f.Avant > 0 {
		cond = append(cond, "id < ?")
		args = append(args, f.Avant)
	}
	return strings.Join(cond, " AND "), args
}

func (c *Console) pageAudit(q *req) {
	f := lireFiltreAudit(q.r.URL.Query())
	f.Reserve = !q.admin()
	f.Regles = c.reglesNommees(q, f.Recherche)
	d := donneesAudit{Categories: append(slices.Clone(categoriesAudit), autresAudit), F: f, Requete: template.URL(f.requete())} // #nosec G203 -- url.Values.Encode
	cond, args := f.condition(q.t, false)
	ls, err := c.lireAuditID(q, cond, args, 200)
	if err != nil {
		c.flash(q, "", err.Error())
	}
	jour := ""
	noms := c.nomsMachinesParID(q.r.Context())
	for _, l := range ls {
		t := time.Unix(l.Le, 0).In(fuseau.Load())
		v := ligneAuditVue{ligneAudit: l, Heure: t.Format("15:04"), Cat: categorieDe(l.Action), Phrase: remplacerPortees(phraseAuditL(q.l, actionPrecise(l), l.Objet), noms),
			Lien: lienAudit(l.Action, l.Objet), Sensible: estSensible(l.Action)}
		if l.Action == "regle" && libelleRegle(l.Objet) != l.Objet {
			v.Technique = l.Objet
		}
		for _, ch := range changementsAudit(q.l, l) {
			// « machine:2 » → nom, aussi dans les valeurs
			ch.Avant, ch.Apres = remplacerPortees(ch.Avant, noms), remplacerPortees(ch.Apres, noms)
			v.Changes = append(v.Changes, ch)
		}
		v.Avant, v.Apres = jsonEtale(l.Avant), jsonEtale(l.Apres)
		if j := libelleJourL(q.l, t, q.t); j != jour {
			v.Jour, jour = j, j
		}
		d.Lignes = append(d.Lignes, v)
	}
	if len(ls) == 200 {
		d.Suivant = ls[len(ls)-1].ID
	}
	if !f.Auto {
		fa := f
		fa.Avant = 0
		cAuto, aAuto := fa.condition(q.t, true)
		_ = c.db.QueryRowContext(q.r.Context(), `SELECT COUNT(*) FROM audit WHERE `+cAuto+` AND `+condAuto, aAuto...).Scan(&d.Masquees) // #nosec G202 -- conditions écrites dans le code ; valeurs en paramètres
	}
	if rows, err := c.db.QueryContext(q.r.Context(), `SELECT DISTINCT qui FROM audit ORDER BY qui LIMIT 100`); err == nil {
		defer rows.Close()
		for rows.Next() {
			var s string
			if rows.Scan(&s) == nil {
				d.Quis = append(d.Quis, s)
			}
		}
		c.lectureIncomplete(rows.Err(), "pageAudit")
	}
	c.rendre(q, "audit", "Journal d'audit", "reglages", d)
}

// libelleJourL : « Aujourd'hui · samedi 15/11 », « Hier · … » ou
// « jeudi 13/11/2026 », dans une langue (« Today · Saturday 15/11 »).
func libelleJourL(l i18n.Langue, t, maintenant time.Time) string {
	m := maintenant.In(t.Location())
	jour := i18n.T(l, [...]string{"dimanche", "lundi", "mardi", "mercredi", "jeudi", "vendredi", "samedi"}[t.Weekday()])
	a, b := t.Format("2006-01-02"), m.Format("2006-01-02")
	switch {
	case a == b:
		return i18n.T(l, "Aujourd'hui") + " · " + jour + " " + t.Format("02/01")
	case a == m.AddDate(0, 0, -1).Format("2006-01-02"):
		return i18n.T(l, "Hier") + " · " + jour + " " + t.Format("02/01")
	}
	return jour + " " + t.Format("02/01/2006")
}

// csvAudit : la vue filtrée en CSV (10 000 lignes au plus).
func (c *Console) csvAudit(q *req) {
	f := lireFiltreAudit(q.r.URL.Query())
	f.Reserve = !q.admin()
	f.Regles = c.reglesNommees(q, f.Recherche)
	cond, args := f.condition(q.t, false)
	ls, err := c.lireAuditID(q, cond, args, 10000)
	if err != nil {
		c.retour(q, "/audit", err, "")
		return
	}
	w := csvTableur(q, "mirador-audit.csv", "Date", "Qui", "Adresse IP", "Catégorie", "Action", "Objet", "Phrase", "Avant", "Après")
	for _, l := range ls {
		_ = w.Write([]string{time.Unix(l.Le, 0).In(fuseau.Load()).Format("2006-01-02 15:04:05"), l.Qui, l.Adresse, q.T(categorieDe(l.Action).Titre),
			l.Action, csvSur(l.Objet), csvSur(phraseAuditL(q.l, actionPrecise(l), l.Objet)), csvSur(jsonLisible(l.Avant)), csvSur(jsonLisible(l.Apres))})
	}
	w.Flush()
}

// csvSur : pas de formule exécutée à l'ouverture dans un tableur.
func csvSur(s string) string { return texte.Cellule(s) }

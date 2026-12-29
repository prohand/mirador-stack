// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/agent/racine"
)

// Racine lit le fichier écrit par l'assistant root (toutes les 15 min) et en
// tire les métriques, avec les noms actuels (SPEC.md § 4.2) :
//
//	node_firewall_input_policy_drop{tool,policy}, node_firewall_input_rules{tool,policy},
//	node_firewall6_input_rules{tool,policy} (IPv6, SPEC § 229),
//	node_firewall_log_rules{tool}, node_firewall_log_rules_unlimited{tool},
//	node_firewall_log_prefix{prefix}, node_firewall_manager{name}
//	smartctl_device_smart_status{device}, smartctl_device_temperature{device,temperature_type}
//	smartctl_device_power_on_seconds{device}, smartctl_device_available_spare{device}
//	smartctl_device_attribute{device,attribute_name,attribute_value_type="raw"}
//	ssl_cert_not_after_timestamp_seconds{path,cn,issuer} (+ not_before)
//	ssl_certs_found_total, ssl_certs_read_errors_total
//	mirador_pbs_* (datastores Proxmox Backup Server, voir AjouterPBS)
//	mirador_pve_invite_info{id,type,nom,noeud}, mirador_pve_invite_mac{id,type,mac}
//	(invités Proxmox, SPEC § 23.7 et § 241)
//	mirador_pve_cluster_*, mirador_pve_noeud_en_ligne,
//	mirador_pve_replication_* (cluster Proxmox, SPEC § 408)
//	mirador_fichier_sensible{fichier,empreinte}, mirador_cles_ssh_lues,
//	mirador_sshd_info{root,mot_de_passe,mot_de_passe_vide} (SPEC § 346 et 347)
//	mirador_tache_systeme{fichier,empreinte}, mirador_taches_systeme_lues,
//	mirador_sudo_sans_mot_de_passe{compte,tout,commandes} (SPEC § 366 et 368)
//	mirador_compte_admin_connexion_timestamp_seconds{compte} (SPEC § 371 ;
//	0 : jamais connecté, -1 : le système ne le garde pas)
//	mirador_cle_ssh_info{compte,genre,taille,empreinte} (SPEC § 398)
//	mirador_cles_ssh_motif_lu, mirador_cles_ssh_ailleurs{motif} (SPEC § 402)
//	mirador_compte_local_info{compte,etat} (SPEC § 404)
//	fichiers choisis, traces, bilan (SPEC § 511 à 513) : voir traces.go
//	mirador_base_fichier_info{chemin,conteneur,moteur,programme},
//	mirador_base_fichier_octets, _journal_octets, _ouverte,
//	_ecriture_timestamp_seconds{chemin,conteneur} (SPEC § 427)
//	mirador_place_* (ce qui remplit les disques, SPEC § 519) : voir place.go
//
// Le fichier n'est relu que s'il a changé (date de modification). Les valeurs
// sont renvoyées à chaque passage (60 s) pour que les séries ne disparaissent
// pas. Un fichier trop vieux (assistant arrêté) n'est plus envoyé : seul son
// âge l'est (mirador_agent_root_age_seconds), pour pouvoir alerter.
type Racine struct {
	chemin     string
	ageMax     time.Duration
	maintenant func() time.Time

	modif    time.Time
	resultat *racine.Resultat

	// Résultats non envoyés (choix de l'interface, SPEC.md § 19). L'assistant
	// root tourne quand même : il ne lit jamais la configuration distante.
	SansPareFeu, SansSmart, SansCertificats bool
	// Proxmox : nœud Proxmox (invités trouvés dans les cgroups) ; l'assistant
	// doit alors savoir lister les invités (FormatRequis).
	Proxmox bool
	// Hyperviseurs : vrai si libvirt, Incus, LXD ou nspawn a des invités
	// (l'assistant doit alors savoir les lister, format 9).
	Hyperviseurs func() bool
	// NomConteneur : nom Docker d'après l'identifiant (nil : Docker pas lu,
	// l'identifiant est envoyé). Docker est relevé après ce collecteur : les
	// noms arrivent au passage suivant.
	NomConteneur func(id string) string
	attenteNoms  int
	nomsBases    map[string]string // derniers noms connus des conteneurs qui ont une base
	nomsTraces   map[string]string // pareil pour les programmes suspects
	// Sys : racine de /sys, pour la température des NVMe en direct (SPEC
	// § 296) ; vide : seulement la valeur SMART de l'assistant.
	Sys        string
	lect       lecteur
	sondesNVMe map[string]string // nvme0 → son fichier temp1_input
	// Certificats retirés un par un dans l'interface (chemins exacts) : lus
	// par l'assistant root, mais pas envoyés (SPEC.md § 21).
	certsIgnores map[string]bool
}

// IgnorerCertificats : chemins des certificats à ne pas envoyer.
func (r *Racine) IgnorerCertificats(chemins []string) {
	if len(chemins) == 0 {
		r.certsIgnores = nil
		return
	}
	r.certsIgnores = make(map[string]bool, len(chemins))
	for _, c := range chemins {
		r.certsIgnores[c] = true
	}
}

// NewRacine crée le collecteur.
func NewRacine(chemin string) *Racine {
	return &Racine{chemin: chemin, ageMax: 2 * time.Hour, maintenant: time.Now}
}

// DisquesVM : disques des VM mesurés par l'assistant root (nœud Proxmox),
// nil si la mesure a plus de 30 min (assistant arrêté).
func (r *Racine) DisquesVM() map[string]racine.DisqueVM {
	if r.resultat == nil || r.maintenant().Sub(r.resultat.DisquesLe) > 30*time.Minute {
		return nil
	}
	return r.resultat.DisquesVM
}

// InvitesHV : invités de libvirt, Incus / LXD et nspawn listés par
// l'assistant root (SPEC § 214.10), nil si la liste a plus de 45 min
// (assistant arrêté : seuls les invités en marche restent, vus dans les
// cgroups).
func (r *Racine) InvitesHV() []racine.InviteHV {
	if r.resultat == nil || r.maintenant().Sub(r.resultat.Horodatage) > 45*time.Minute {
		return nil
	}
	return r.resultat.InvitesHV
}

func (r *Racine) Nom() string { return "racine" }
func (r *Racine) Lent() bool  { return true }

func (r *Racine) Collecter(b *metrics.Batch) error {
	info, err := os.Stat(r.chemin)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil // assistant pas (encore) installé ou pas encore passé
		}
		return err
	}
	if !info.ModTime().Equal(r.modif) {
		res, err := racine.Lire(r.chemin)
		if err != nil {
			return err
		}
		r.resultat, r.modif = res, info.ModTime()
	}
	res := r.resultat
	age := r.maintenant().Sub(res.Horodatage)
	b.Add("mirador_agent_root_age_seconds", age.Seconds())
	b.Add("mirador_agent_root_errors", float64(len(res.Erreurs)))
	// Version de l'assistant root : il n'est mis à jour qu'en relançant le
	// script d'installation (jamais par la mise à jour automatique) ;
	// l'interface signale un écart avec la version de l'agent.
	if res.Version != "" {
		b.Add("mirador_agent_root_info", 1, metrics.L("version", res.Version))
	}
	// L'assistant a-t-il tout ce que cet agent sait lui demander ? (pas une
	// simple comparaison de versions : l'assistant ne change pas à chaque
	// version de l'agent).
	b.Add("mirador_agent_root_a_jour", bool01(res.Format >= racine.FormatRequis(r.Proxmox, r.Hyperviseurs != nil && r.Hyperviseurs())))
	if age > r.ageMax {
		return nil
	}

	r.ajouterBases(b, res.Bases)
	r.ajouterPlace(b, res.Place)
	if res.BasesRefus != nil {
		b.Add("mirador_bases_fichier_refus", float64(*res.BasesRefus))
	}

	// Fichiers sensibles (empreinte seulement) et réglages du serveur SSH
	// (SPEC § 346 et 347).
	if s := res.Securite; s != nil {
		for _, f := range s.Fichiers {
			b.Add("mirador_fichier_sensible", 1, metrics.L("fichier", f.Chemin), metrics.L("empreinte", f.Empreinte))
		}
		b.Add("mirador_cles_ssh_lues", bool01(s.ClesLues))
		// Ce qui se lance tout seul (SPEC § 366), sudo sans mot de passe (§ 368).
		for _, f := range s.Taches {
			b.Add("mirador_tache_systeme", 1, metrics.L("fichier", f.Chemin), metrics.L("empreinte", f.Empreinte))
		}
		if s.TachesLues {
			b.Add("mirador_taches_systeme_lues", 1)
		}
		for _, x := range s.SudoSansMdp {
			b.Add("mirador_sudo_sans_mot_de_passe", 1, metrics.L("compte", x.Qui), metrics.L("tout", strconv.FormatBool(x.Tout)),
				metrics.L("commandes", strconv.Itoa(x.Commandes)))
		}
		for _, x := range s.ComptesAdmin {
			b.Add("mirador_compte_admin_connexion_timestamp_seconds", float64(x.Derniere), metrics.L("compte", x.Nom))
		}
		for _, k := range s.ClesSSH {
			b.Add("mirador_cle_ssh_info", 1, metrics.L("compte", k.Compte), metrics.L("genre", k.Genre),
				metrics.L("taille", strconv.Itoa(k.Taille)), metrics.L("empreinte", k.Empreinte))
		}
		if s.MotifLu {
			b.Add("mirador_cles_ssh_motif_lu", 1)
		}
		for _, x := range s.ClesAilleurs {
			b.Add("mirador_cles_ssh_ailleurs", 1, metrics.L("motif", x))
		}
		for _, x := range s.Comptes {
			b.Add("mirador_compte_local_info", 1, metrics.L("compte", x.Nom), metrics.L("etat", map[bool]string{false: "ouvert", true: "bloque"}[x.Bloque]))
		}
		if len(s.SSHD) > 0 {
			b.Add("mirador_sshd_info", 1, metrics.L("root", s.SSHD["root"]), metrics.L("mot_de_passe", s.SSHD["mot_de_passe"]),
				metrics.L("mot_de_passe_vide", s.SSHD["mot_de_passe_vide"]))
		}
		r.ajouterSurveillance(b, s)
	}

	// Invités Proxmox : nom et configuration (la consommation vient de
	// collect.Proxmox, lue dans les cgroups).
	if pve := res.Proxmox; pve != nil {
		for i := range pve.Invites {
			inv := &pve.Invites[i]
			l := [2]metrics.Label{metrics.L("id", inv.ID), metrics.L("type", inv.Type)}
			b.Add("mirador_pve_invite_info", 1, l[0], l[1], metrics.L("nom", inv.Nom), metrics.L("noeud", pve.Noeud))
			if inv.Memoire > 0 {
				b.Add("mirador_pve_invite_memoire_max_octets", float64(inv.Memoire)*1024*1024, l[:]...)
			}
			if inv.Coeurs > 0 {
				b.Add("mirador_pve_invite_coeurs", float64(inv.Coeurs), l[:]...)
			}
			// Adresses MAC des cartes : relient la VM à son hôte sur le
			// schéma physique, même avec un autre nom (SPEC § 241).
			for _, mac := range inv.Macs {
				b.Add("mirador_pve_invite_mac", 1, l[0], l[1], metrics.L("mac", mac))
			}
		}
		// VM et conteneurs qu'aucune sauvegarde planifiée ne couvre (SPEC § 95).
		if pve.CouvertureLue {
			noms := map[string]*racine.Invite{}
			for i := range pve.Invites {
				noms[pve.Invites[i].ID] = &pve.Invites[i]
			}
			for _, id := range pve.SansSauvegarde {
				if inv := noms[id]; inv != nil {
					b.Add("mirador_pve_invite_sans_sauvegarde", 1, metrics.L("id", id), metrics.L("type", inv.Type), metrics.L("nom", inv.Nom))
				}
			}
		}
	}

	r.ajouterCluster(b, res)

	// Sauvegardes et tâches Proxmox VE / Backup Server (SPEC § 80).
	for _, t := range res.Taches {
		code := 0
		if !t.OK {
			code = 1
		}
		var prochaine time.Time
		if t.Detail != nil {
			prochaine = t.Detail.Prochaine
		}
		AjouterTache(b, t.Source, t.Nom, t.Debut, t.Fin, code, prochaine)
		if t.Message != "" {
			b.Add("mirador_tache_message", 1, metrics.L("source", t.Source), metrics.L("tache", t.Nom), metrics.L("message", t.Message))
		}
		if t.Detail != nil {
			AjouterDetailSauvegarde(b, t.Source, t.Nom, t.Detail)
		}
	}

	// Datastores Proxmox Backup Server (SPEC § 198).
	AjouterPBS(b, res.PBS)

	if pf := res.PareFeu; pf != nil && !r.SansPareFeu {
		l := [2]metrics.Label{metrics.L("tool", pf.Outil), metrics.L("policy", pf.Politique)}
		b.Add("node_firewall_input_policy_drop", bool01(pf.Restrictif()), l[:]...)
		b.Add("node_firewall_input_rules", float64(pf.Regles), l[:]...)
		// Journalisation des blocages (SPEC § 136) : nombre de règles, sans
		// limite de débit, préfixes (10 au plus), outil qui les pose.
		if j := pf.Journal; j != nil {
			outil := metrics.L("tool", pf.Outil)
			b.Add("node_firewall_log_rules", float64(j.Regles), outil)
			b.Add("node_firewall_log_rules_unlimited", float64(j.SansLimite), outil)
			for i, p := range j.Prefixes {
				if i >= 10 || len(p) > 40 {
					break
				}
				b.Add("node_firewall_log_prefix", 1, metrics.L("prefix", p))
			}
		}
		// IPv6 (SPEC § 229) : politique d'INPUT, absente si inconnue.
		if p6 := pf.IPv6; p6 != nil {
			b.Add("node_firewall6_input_rules", float64(p6.Regles), metrics.L("tool", p6.Outil), metrics.L("policy", p6.Politique))
		}
		if pf.Gestion == "ufw" || pf.Gestion == "firewalld" {
			b.Add("node_firewall_manager", 1, metrics.L("name", pf.Gestion))
		}
	}

	for i := range res.Smart {
		if r.SansSmart {
			break
		}
		d := &res.Smart[i]
		dev := metrics.L("device", d.Nom)
		if d.SanteOK != nil {
			b.Add("smartctl_device_smart_status", bool01(*d.SanteOK), dev)
		}
		if d.Temperature != nil {
			temp := *d.Temperature
			if v, ok := r.temperatureNVMe(d.Nom); ok {
				temp = v
			}
			b.Add("smartctl_device_temperature", temp, dev, metrics.L("temperature_type", "current"))
		}
		if d.HeuresMarche != nil {
			b.Add("smartctl_device_power_on_seconds", *d.HeuresMarche*3600, dev)
		}
		if d.ReserveNVMe != nil {
			b.Add("smartctl_device_available_spare", *d.ReserveNVMe, dev)
		}
		for nom, v := range d.Attributs {
			b.Add("smartctl_device_attribute", float64(v), dev,
				metrics.L("attribute_name", nom), metrics.L("attribute_value_type", "raw"))
		}
	}

	if c := res.Certificats; c != nil && !r.SansCertificats {
		envoyes := 0
		for i := range c.Liste {
			cert := &c.Liste[i]
			if r.certsIgnores[cert.Chemin] {
				continue
			}
			envoyes++
			l := [3]metrics.Label{metrics.L("path", cert.Chemin), metrics.L("cn", cert.CN), metrics.L("issuer", cert.Emetteur)}
			b.Add("ssl_cert_not_after_timestamp_seconds", float64(cert.Fin.Unix()), l[:]...)
			b.Add("ssl_cert_not_before_timestamp_seconds", float64(cert.Debut.Unix()), l[:]...)
		}
		// Compte rendu des chemins ajoutés dans l'interface.
		for _, m := range c.Motifs {
			ch := metrics.L("chemin", m.Motif)
			b.Add("mirador_agent_certificats_chemin_fichiers", float64(m.Fichiers), ch)
			b.Add("mirador_agent_certificats_chemin_lus", float64(m.Lus), ch)
			for raison, n := range map[string]int{"cle": m.Cles, "hors_dossier": m.HorsDossier,
				"illisible": m.Illisibles, "double": m.Doubles} {
				if n > 0 {
					b.Add("mirador_agent_certificats_chemin_ecartes", float64(n), ch, metrics.L("raison", raison))
				}
			}
		}
		// Trouvés = certificats envoyés (les retirés ne comptent plus).
		b.Add("ssl_certs_found_total", float64(envoyes))
		b.Add("ssl_certs_read_errors_total", float64(c.Erreurs))
	}
	return nil
}

// ajouterCluster : quorum, autres nœuds et réplications d'un nœud Proxmox
// (SPEC § 408). Rien si le relevé a plus de 45 min (assistant arrêté) : un
// vieux « tout va bien » ne vaut rien.
func (r *Racine) ajouterCluster(b *metrics.Batch, res *racine.Resultat) {
	if r.maintenant().Sub(res.ClusterLe) > 45*time.Minute {
		return
	}
	if c := res.Cluster; c != nil {
		nom := metrics.L("cluster", c.Nom)
		b.Add("mirador_pve_cluster_info", 1, nom, metrics.L("noeud", c.Noeud))
		b.Add("mirador_pve_cluster_quorum", bool01(c.Quorum), nom)
		for _, n := range c.Noeuds {
			b.Add("mirador_pve_noeud_en_ligne", bool01(n.EnLigne), nom, metrics.L("noeud", n.Nom))
		}
	}
	for _, x := range res.Replications {
		id, cible := metrics.L("id", x.ID), metrics.L("cible", x.Cible)
		b.Add("mirador_pve_replication_echecs", float64(x.Echecs), id, cible)
		if !x.Derniere.IsZero() {
			b.Add("mirador_pve_replication_timestamp_seconds", float64(x.Derniere.Unix()), id, cible)
		}
	}
}

// reNVMe : contrôleur NVMe, avec ou sans numéro d'espace (nvme0, nvme0n1).
var reNVMe = regexp.MustCompile(`^(nvme[0-9]+)(n[0-9]+)?$`)

// temperatureNVMe lit la température d'un disque NVMe donnée par le noyau
// (la même que celle de smartctl, lisible sans root). La valeur SMART de
// l'assistant a jusqu'à 30 min, parfois plus : répétée chaque minute, un seul
// pic suffisait à déclencher « Disque chaud » (SPEC § 296).
// Faux si ce n'est pas un NVMe ou si le noyau ne la donne pas : la valeur
// SMART est alors gardée.
func (r *Racine) temperatureNVMe(disque string) (float64, bool) {
	m := reNVMe.FindStringSubmatch(disque)
	if r.Sys == "" || m == nil {
		return 0, false
	}
	chemin := r.sondesNVMe[m[1]]
	if chemin == "" {
		if chemin = sondeNVMe(r.Sys, m[1]); chemin == "" {
			return 0, false
		}
		if r.sondesNVMe == nil {
			r.sondesNVMe = map[string]string{}
		}
		r.sondesNVMe[m[1]] = chemin
	}
	data, err := r.lect.lire(chemin)
	if err != nil {
		delete(r.sondesNVMe, m[1]) // disque retiré ou renuméroté : cherché de nouveau
		return 0, false
	}
	v, ok := entierSigne(trim(data))
	return float64(v) / 1000, ok
}

// sondeNVMe : temp1_input (température générale) du contrôleur. Selon le
// noyau, le capteur est rangé sous le contrôleur ou sous sa carte PCI.
func sondeNVMe(sys, controleur string) string {
	base := filepath.Join(sys, "class", "nvme", controleur)
	for _, motif := range []string{"hwmon[0-9]*", "hwmon/hwmon[0-9]*", "device/hwmon/hwmon[0-9]*"} {
		if l, _ := filepath.Glob(filepath.Join(base, motif, "temp1_input")); len(l) > 0 {
			return l[0]
		}
	}
	return ""
}

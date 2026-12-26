// SPDX-License-Identifier: GPL-3.0-or-later

package main

// Service Windows (SPEC § 168).
//
//   - Le gestionnaire de services lance mirador-agent.exe : lancerService
//     répond aux ordres « arrêter » et « arrêt du système » et fait tourner
//     l'agent. Configuration changée (relance.Code) : l'agent repart dans le
//     même processus (pas d'« exec » sous Windows).
//   - Messages de l'agent : fichier donnees\agent.log (4 Mio, puis
//     agent.log.1), lisible par les administrateurs.
//   - « mirador-agent.exe -service installer » (administrateur) : dossiers et
//     droits, service sous le compte virtuel NT SERVICE\mirador-agent
//     (aucun mot de passe, aucun droit d'administrateur), relance en cas
//     d'échec. « -service desinstaller » l'arrête et le retire (les
//     dossiers restent : l'installateur PowerShell les efface s'il le faut).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/relance"
)

// nomService : nom du service, et donc du compte virtuel NT SERVICE\mirador-agent.
const nomService = "mirador-agent"

// compteService : compte virtuel propre au service (créé par Windows).
const compteService = `NT SERVICE\` + nomService

// lancerService : vrai si le programme a été lancé par le gestionnaire de services.
func lancerService(args []string) (int, bool) {
	ok, err := svc.IsWindowsService()
	if err != nil || !ok {
		return 0, false
	}
	s := &service{args: args}
	if err := svc.Run(nomService, s); err != nil {
		return 1, true
	}
	return s.code, true
}

type service struct {
	args []string
	code int
}

// Execute : boucle du service (interface svc.Handler).
func (s *service) Execute(_ []string, ordres <-chan svc.ChangeRequest, etat chan<- svc.Status) (bool, uint32) {
	etat <- svc.Status{State: svc.StartPending}
	journal := ouvrirJournalFichier(filepath.Join(config.DossierEtat, "agent.log"))
	defer journal.Close()

	ctx, arreter := context.WithCancel(context.Background())
	defer arreter()
	fini := make(chan int, 1)
	go func() {
		for {
			code := lancerAvec(ctx, s.args, journal, journal)
			if code == relance.Code && ctx.Err() == nil {
				fmt.Fprintln(journal, "configuration modifiée : l'agent repart")
				continue
			}
			fini <- code
			return
		}
	}()
	etat <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case code := <-fini:
			// Arrêt de lui-même (configuration invalide, token refusé…) :
			// code ≠ 0, le gestionnaire relance le service (actions de reprise).
			s.code = code
			etat <- svc.Status{State: svc.StopPending}
			return code != 0, uint32(code) // #nosec G115 -- petit code de sortie
		case o := <-ordres:
			switch o.Cmd {
			case svc.Interrogate:
				etat <- o.CurrentStatus
			case svc.Stop, svc.Shutdown:
				// L'agent garde 5 s pour envoyer, 5 s pour finir : 15 s annoncées.
				etat <- svc.Status{State: svc.StopPending, WaitHint: 15000}
				arreter()
				select {
				case <-fini:
				case <-time.After(14 * time.Second):
				}
				return false, 0
			}
		}
	}
}

// --- Journal dans un fichier ------------------------------------------------------------

// tailleJournal : au-delà, agent.log devient agent.log.1 (l'ancien est effacé).
const tailleJournal = 4 << 20

type journalFichier struct {
	mu     sync.Mutex
	chemin string
	f      *os.File
	taille int64
}

// ouvrirJournalFichier : sans fichier possible, les messages sont perdus
// (le service tourne quand même).
func ouvrirJournalFichier(chemin string) *journalFichier {
	j := &journalFichier{chemin: chemin}
	j.ouvrir()
	return j
}

func (j *journalFichier) ouvrir() {
	f, err := os.OpenFile(j.chemin, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) // #nosec G304 -- chemin fixe
	if err != nil {
		j.f = nil
		return
	}
	j.f = f
	if info, err := f.Stat(); err == nil {
		j.taille = info.Size()
	}
}

func (j *journalFichier) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.f == nil {
		return len(p), nil
	}
	if j.taille+int64(len(p)) > tailleJournal {
		_ = j.f.Close()
		_ = os.Rename(j.chemin, j.chemin+".1")
		j.taille = 0
		j.ouvrir()
		if j.f == nil {
			return len(p), nil
		}
	}
	n, err := j.f.Write(p)
	j.taille += int64(n)
	return n, err
}

func (j *journalFichier) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.f == nil {
		return nil
	}
	return j.f.Close()
}

var _ io.WriteCloser = (*journalFichier)(nil)

// --- Installation -----------------------------------------------------------------------

func gererService(action, cheminConfig string) error {
	switch action {
	case "installer":
		return installerService(cheminConfig)
	case "desinstaller":
		return desinstallerService()
	}
	return fmt.Errorf("action %q inconnue : installer ou desinstaller", action)
}

// installerService crée (ou met à jour) le service, puis pose les droits des
// dossiers (il faut que le compte virtuel existe, donc le service d'abord).
func installerService(cheminConfig string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if !filepath.IsAbs(cheminConfig) {
		return errors.New("-config doit être un chemin absolu")
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("gestionnaire de services : %w (lancer en administrateur)", err)
	}
	defer m.Disconnect()
	c := mgr.Config{
		DisplayName:      "mirador-agent",
		Description:      "Agent de supervision mirador-stack : envoie les mesures en HTTPS, n'ouvre aucun port.",
		StartType:        mgr.StartAutomatic,
		DelayedAutoStart: true,
		ErrorControl:     mgr.ErrorNormal,
		ServiceStartName: compteService,
		SidType:          windows.SERVICE_SID_TYPE_UNRESTRICTED,
	}
	s, err := m.OpenService(nomService)
	if err == nil {
		// Réinstallation : même service, chemin et réglages remis à jour.
		ancien, err := s.Config()
		if err != nil {
			s.Close()
			return err
		}
		c.ServiceType = ancien.ServiceType
		c.BinaryPathName = ligneCommande(exe, cheminConfig)
		err = s.UpdateConfig(c)
		if err != nil {
			s.Close()
			return err
		}
	} else {
		s, err = m.CreateService(nomService, exe, c, "-config", cheminConfig)
		if err != nil {
			return fmt.Errorf("création du service : %w", err)
		}
	}
	defer s.Close()
	// Relance après 10 s, 30 s puis 60 s ; compteur remis à zéro après un jour.
	reprise := []mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 10 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 60 * time.Second},
	}
	if err := s.SetRecoveryActions(reprise, 86400); err != nil {
		return fmt.Errorf("actions de reprise : %w", err)
	}
	if err := s.SetRecoveryActionsOnNonCrashFailures(true); err != nil {
		return fmt.Errorf("actions de reprise : %w", err)
	}
	if err := fermerDossiers(); err != nil {
		return err
	}
	// Journal de sécurité (SPEC § 359) : facultatif, l'agent tourne sans.
	if err := droitJournaux("NetLocalGroupAddMembers"); err != nil {
		fmt.Fprintln(os.Stderr, "attention : journal de sécurité non lisible par l'agent :", err)
	}
	return nil
}

// droitJournaux ajoute (NetLocalGroupAddMembers) ou retire
// (NetLocalGroupDelMembers) le compte du service au groupe intégré « Lecteurs des
// journaux d'événements » (S-1-5-32-573 ; son nom dépend de la langue) : il
// peut lire les journaux, et rien d'autre.
func droitJournaux(appel string) error {
	sid, _, _, err := windows.LookupSID("", compteService)
	if err != nil {
		return err
	}
	g, err := windows.StringToSid("S-1-5-32-573")
	if err != nil {
		return err
	}
	groupe, _, _, err := g.LookupAccount("")
	if err != nil {
		return err
	}
	nom, err := windows.UTF16PtrFromString(groupe)
	if err != nil {
		return err
	}
	membre := struct{ sid *windows.SID }{sid} // LOCALGROUP_MEMBERS_INFO_0
	r, _, _ := windows.NewLazySystemDLL("netapi32.dll").NewProc(appel).Call(
		0, uintptr(unsafe.Pointer(nom)), 0, uintptr(unsafe.Pointer(&membre)), 1) // #nosec G103 -- appel système
	const dejaMembre = 1378 // ERROR_MEMBER_IN_ALIAS
	if r != 0 && r != dejaMembre {
		return syscall.Errno(r)
	}
	return nil
}

// ligneCommande : chemin de l'exécutable et options, entre guillemets s'il
// le faut (« C:\Program Files\… » contient une espace), comme CreateService.
func ligneCommande(exe, cheminConfig string) string {
	return syscall.EscapeArg(exe) + " -config " + syscall.EscapeArg(cheminConfig)
}

// poserDroits : dossiers de l'agent et leurs droits (SDDL).
//   - mirador-agent (configuration) : SYSTEM et Administrateurs en contrôle
//     total, le service en lecture seule ;
//   - mirador-agent\donnees (état, token, tampon, journal) : le service en
//     modification. Droits hérités par les fichiers, pas par les dossiers
//     parents (« P » : héritage coupé).
func poserDroits(sid *windows.SID) error {
	s := sid.String()
	dossiers := []struct{ chemin, sddl string }{
		{config.DossierConfig, "D:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FR;;;" + s + ")"},
		{config.DossierEtat, "D:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1301bf;;;" + s + ")"},
	}
	for _, d := range dossiers {
		if err := os.MkdirAll(d.chemin, 0o750); err != nil {
			return err
		}
		if err := appliquerSDDL(d.chemin, d.sddl); err != nil {
			return fmt.Errorf("droits de %s : %w", d.chemin, err)
		}
	}
	return nil
}

// fermerDossiers : dossiers de l'agent vérifiés, créés et fermés. Un dossier
// douteux est mis de côté. La vérification est refaite une fois les droits
// posés (plus personne d'autre ne peut alors y écrire) : un fichier glissé
// entre-temps est vu aussi (SPEC § 435).
func fermerDossiers() error {
	sid, err := windows.StringToSid(sidService(nomService))
	if err != nil {
		return err
	}
	for range 3 {
		if _, err := assainir(config.DossierConfig, sid); err != nil {
			return err
		}
		if err := poserDroits(sid); err != nil {
			return err
		}
		ecarte, err := assainir(config.DossierConfig, sid)
		if err != nil {
			return err
		}
		if !ecarte {
			return nil
		}
	}
	return fmt.Errorf("%s : un autre compte y écrit pendant l'installation", config.DossierConfig)
}

// --- Dossier créé d'avance par un utilisateur (revue du 09/12) ---------------
// C:\ProgramData laisse tout utilisateur y créer un dossier, dont il devient
// propriétaire : il garderait le droit de changer les droits (et donc de
// remplacer agent.conf ou de lire le token) même après poserDroits. Un
// dossier (ou un fichier dedans) dont le propriétaire n'est ni SYSTEM, ni
// Administrateurs, ni TrustedInstaller, ni le compte du service, ou un point
// de jonction / lien, fait mettre tout le dossier de côté
// (« mirador-agent.suspect-… ») : l'agent repart d'un dossier neuf (un
// nouveau jeton d'enrôlement est alors nécessaire).

// sidTrustedInstaller : NT SERVICE\TrustedInstaller.
const sidTrustedInstaller = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"

// proprietaireSur : le propriétaire de chemin est-il un compte de confiance ?
func proprietaireSur(chemin string, service *windows.SID) (bool, error) {
	sd, err := windows.GetNamedSecurityInfo(chemin, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false, err
	}
	o, _, err := sd.Owner()
	if err != nil {
		return false, err
	}
	if o.IsWellKnown(windows.WinLocalSystemSid) || o.IsWellKnown(windows.WinBuiltinAdministratorsSid) || o.Equals(service) {
		return true, nil
	}
	ti, err := windows.StringToSid(sidTrustedInstaller)
	return err == nil && o.Equals(ti), nil
}

// pointDAnalyse : jonction, lien symbolique ou autre point d'analyse.
func pointDAnalyse(chemin string) bool {
	p, err := windows.UTF16PtrFromString(chemin)
	if err != nil {
		return true
	}
	a, err := windows.GetFileAttributes(p)
	return err != nil || a&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

// douteux : première entrée suspecte de l'arborescence (vide : aucune).
// Les jonctions ne sont jamais suivies (vérifiées avant d'y entrer).
func douteux(dossier string, service *windows.SID) (string, error) {
	trouve := ""
	err := filepath.WalkDir(dossier, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		ok, err := proprietaireSur(p, service)
		if err != nil {
			return err
		}
		if !ok || pointDAnalyse(p) {
			trouve = p
			return fs.SkipAll
		}
		return nil
	})
	return trouve, err
}

// assainir : met le dossier de côté s'il contient quoi que ce soit de
// douteux (ecarte : vrai). Rien à faire s'il n'existe pas encore.
func assainir(dossier string, service *windows.SID) (ecarte bool, err error) {
	if _, err := os.Lstat(dossier); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	suspect, err := douteux(dossier, service)
	if err != nil {
		return false, fmt.Errorf("vérification de %s : %w", dossier, err)
	}
	if suspect == "" {
		return false, nil
	}
	// Renommer suffit : Administrateurs et SYSTEM ont « supprimer les
	// sous-dossiers » sur C:\ProgramData, quels que soient les droits du
	// dossier lui-même. Rien n'est effacé (à examiner).
	cote := dossier + ".suspect-" + time.Now().Format("20060102-150405.000")
	if err := os.Rename(dossier, cote); err != nil {
		return false, fmt.Errorf("%s n'appartient pas à un administrateur (%s) et ne peut pas être mis de côté : %w", dossier, suspect, err)
	}
	fmt.Fprintf(os.Stderr, "attention : %s n'appartenait pas à un administrateur (%s) : mis de côté dans %s\n", dossier, suspect, cote)
	return true, nil
}

func appliquerSDDL(chemin, sddl string) error {
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(chemin, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}

// installerDepuisMSI (SPEC § 170) : service, dossiers et droits, puis
// fichiers (ils héritent des droits), vérification et démarrage.
func installerDepuisMSI(plan planMSI) error {
	cheminConfig := filepath.Join(config.DossierConfig, "agent.conf")
	if err := installerService(cheminConfig); err != nil {
		return err
	}
	if err := plan.ecrire(config.DossierConfig, config.DossierEtat); err != nil {
		return err
	}
	var msg bytes.Buffer
	if lancer([]string{"-verifier", "-config", cheminConfig}, io.Discard, &msg) != 0 {
		return fmt.Errorf("configuration refusée par l'agent : %s", strings.TrimSpace(msg.String()))
	}
	return demarrerService()
}

// demarrerService : (re)démarre le service et attend qu'il tourne (30 s au plus).
func demarrerService() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(nomService)
	if err != nil {
		return err
	}
	defer s.Close()
	attendre := func(voulu svc.State) svc.State {
		limite := time.Now().Add(30 * time.Second)
		for {
			st, err := s.Query()
			if err != nil || st.State == voulu || time.Now().After(limite) {
				return st.State
			}
			time.Sleep(500 * time.Millisecond)
		}
	}
	if st, err := s.Query(); err == nil && st.State != svc.Stopped {
		// Réparation : le service tournait encore, il repart avec la configuration écrite.
		if _, err := s.Control(svc.Stop); err == nil {
			attendre(svc.Stopped)
		}
	}
	if err := s.Start(); err != nil {
		return fmt.Errorf("démarrage du service : %w", err)
	}
	if attendre(svc.Running) != svc.Running {
		return errors.New("le service ne démarre pas (voir donnees\\agent.log)")
	}
	return nil
}

// desinstallerService : arrêt (30 s au plus) puis suppression du service.
func desinstallerService() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("gestionnaire de services : %w (lancer en administrateur)", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(nomService)
	if err != nil {
		return nil // déjà retiré
	}
	defer s.Close()
	if st, err := s.Control(svc.Stop); err == nil {
		limite := time.Now().Add(30 * time.Second)
		for st.State != svc.Stopped && time.Now().Before(limite) {
			time.Sleep(500 * time.Millisecond)
			if st, err = s.Query(); err != nil {
				break
			}
		}
	}
	// Le compte virtuel disparaît avec le service : sorti du groupe avant.
	_ = droitJournaux("NetLocalGroupDelMembers")
	return s.Delete()
}

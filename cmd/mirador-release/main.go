// SPDX-License-Identifier: GPL-3.0-or-later

// mirador-release : signe les versions de mirador-agent, sur le poste de
// l'utilisateur (Windows). Jamais sur le serveur.
//
// Utilisation :
//
//	mirador-release cle [-sortie cle-mirador.json]
//	    crée la clé de signature, chiffrée par une phrase de passe ;
//	    affiche la clé PUBLIQUE à coller dans l'interface (Mises à jour des agents)
//	mirador-release signer -cle cle-mirador.json -version 1.2.3 -arch amd64 [-retour-autorise] BINAIRE
//	    écrit BINAIRE.manifeste.json (à publier avec le binaire sur le serveur)
//	mirador-release cle-double [-sortie cle-mirador-double.json]
//	    crée la nouvelle clé (P-384 et ML-DSA, SPEC § 578) et, à côté, le fichier
//	    .publique.txt de sa clé publique
//	mirador-release signer-double -cle cle-mirador-double.json MANIFESTE [BINAIRE]
//	    ajoute les nouvelles signatures : écrit le fichier .signatures.json
//	mirador-release annoncer-cle -cle cle-mirador.json cle-mirador-double.publique.txt
//	    signe la nouvelle clé publique avec l'actuelle (SPEC § 579) : écrit
//	    mirador-nouvelle-cle.json, à coller dans l'interface
//	mirador-release verifier -publique CLE_PUBLIQUE MANIFESTE BINAIRE
//	mirador-release -version
//
// La phrase de passe est toujours demandée au clavier (jamais en option, ni
// dans un fichier, ni dans une variable d'environnement).
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/term"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/release"
	"mirador-stack/internal/signature"
	"mirador-stack/internal/version"
)

func main() {
	phrase := lirePhraseClavier
	// Signature automatique par la CI (tag de version, SPEC § 18.26) : la
	// phrase de passe vient d'un secret GitHub, pas du clavier.
	if os.Getenv("MIRADOR_PHRASE") != "" {
		phrase = lirePhraseEnv
	}
	os.Exit(lancer(os.Args[1:], os.Stdout, os.Stderr, phrase))
}

// lirePhraseEnv : phrase dans MIRADOR_PHRASE (CI seulement), retirée de
// l'environnement aussitôt lue.
func lirePhraseEnv(string) ([]byte, error) {
	p := os.Getenv("MIRADOR_PHRASE")
	_ = os.Unsetenv("MIRADOR_PHRASE")
	if p == "" {
		return nil, errors.New("MIRADOR_PHRASE vide")
	}
	return []byte(p), nil
}

// lirePhrase : remplaçable dans les tests.
type lirePhrase func(invite string) ([]byte, error)

func lirePhraseClavier(invite string) ([]byte, error) {
	fd := int(os.Stdin.Fd()) // #nosec G115 -- descripteur de l'entrée standard
	if !term.IsTerminal(fd) {
		return nil, errors.New("la phrase de passe doit être tapée au clavier (pas de redirection)")
	}
	fmt.Fprint(os.Stderr, invite)
	p, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	return p, err
}

const aide = `mirador-release : signature des versions de mirador-agent

  cle [-sortie FICHIER]                                   créer la clé de signature
  signer -cle FICHIER -version X.Y.Z -arch amd64|arm64|arm [-produit mirador-collector|mirador-maj-serveur] [-retour-autorise] BINAIRE
  signer-image -cle FICHIER -version X.Y.Z -empreinte sha256:… [-sortie MANIFESTE]
                                                          signer l'image Docker du serveur (SPEC § 102)
  cle-double [-sortie FICHIER]                            créer la nouvelle clé (P-384 et ML-DSA)
  signer-double -cle FICHIER MANIFESTE [BINAIRE]          ajouter les nouvelles signatures (sans binaire : image Docker)
  annoncer-cle -cle FICHIER [-sortie DOCUMENT] CLE_PUBLIQUE.txt
                                                          signer la nouvelle clé publique avec l'actuelle
  verifier -publique CLE MANIFESTE BINAIRE
  -version`

func lancer(args []string, sortie, erreurs io.Writer, phrase lirePhrase) int {
	if len(args) == 0 {
		fmt.Fprintln(sortie, aide)
		return 0
	}
	if args[0] == "-version" || args[0] == "--version" {
		fmt.Fprintln(sortie, "mirador-release", version.Complete())
		return 0
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.SetOutput(erreurs)
	sortieCle := fs.String("sortie", "cle-mirador.json", "fichier de clé à créer")
	fichierCle := fs.String("cle", "cle-mirador.json", "fichier de clé")
	ver := fs.String("version", "", "version (1.2.3)")
	arch := fs.String("arch", "amd64", "architecture (amd64, arm64, arm = ARMv7)")
	produit := fs.String("produit", protocole.ProduitAgent, "produit signé : mirador-agent, mirador-collector ou mirador-maj-serveur")
	retour := fs.Bool("retour-autorise", false, "autoriser l'installation par-dessus une version plus récente (retour arrière)")
	publique := fs.String("publique", "", "clé publique (base64)")
	empreinte := fs.String("empreinte", "", "empreinte de l'image Docker (sha256:…)")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	var err error
	switch args[0] {
	case "cle":
		err = creerCle(*sortieCle, sortie, phrase)
	case "cle-double":
		dest := *sortieCle
		if dest == "cle-mirador.json" {
			dest = "cle-mirador-double.json"
		}
		err = creerCleDouble(dest, sortie, phrase)
	case "annoncer-cle":
		if fs.NArg() != 1 {
			err = errors.New("le fichier .publique.txt de la nouvelle clé attendu")
			break
		}
		dest := *sortieCle
		if dest == "cle-mirador.json" {
			dest = "mirador-nouvelle-cle.json"
		}
		err = annoncerCle(*fichierCle, fs.Arg(0), dest, sortie, phrase)
	case "signer-double":
		if fs.NArg() != 1 && fs.NArg() != 2 {
			err = errors.New("un manifeste attendu, puis son binaire")
			break
		}
		err = signerDouble(*fichierCle, fs.Arg(0), fs.Arg(1), sortie, phrase)
	case "signer":
		if fs.NArg() != 1 {
			err = errors.New("un binaire attendu")
			break
		}
		err = signer(*fichierCle, fs.Arg(0), *produit, *ver, *arch, *retour, sortie, phrase)
	case "signer-image":
		dest := *sortieCle
		if dest == "cle-mirador.json" {
			dest = "mirador-server-image-" + *ver + ".manifeste.json"
		}
		err = signerImage(*fichierCle, *empreinte, *ver, dest, sortie, phrase)
	case "verifier":
		if fs.NArg() != 2 {
			err = errors.New("un manifeste et un binaire attendus")
			break
		}
		err = verifier(fs.Arg(0), fs.Arg(1), *publique, sortie)
	default:
		err = fmt.Errorf("commande inconnue %q\n%s", args[0], aide)
	}
	if err != nil {
		fmt.Fprintf(erreurs, "erreur : %v\n", err)
		return 1
	}
	return 0
}

func creerCle(chemin string, sortie io.Writer, phrase lirePhrase) error {
	f, err := ecrireCle(chemin, phrase, release.NouvelleCle)
	if err != nil {
		return err
	}
	fmt.Fprintf(sortie, "Clé créée : %s (chiffrée ; gardez-en une copie hors de ce PC, avec la phrase de passe à part).\n", chemin)
	fmt.Fprintf(sortie, "Clé PUBLIQUE (pas un secret), à coller dans l'interface : Mises à jour des agents › Clé publique :\n%s\n", f.Publique)
	fmt.Fprintf(sortie, "Empreinte : %s (la même s'affiche dans l'interface et à l'installation de l'agent)\n", release.EmpreintePublique(f.Publique))
	return nil
}

// creerCleDouble : la clé publique (2 700 caractères) est aussi écrite dans un
// fichier, plus facile à copier qu'à l'écran.
func creerCleDouble(chemin string, sortie io.Writer, phrase lirePhrase) error {
	f, err := ecrireCle(chemin, phrase, release.NouvelleCleDouble)
	if err != nil {
		return err
	}
	pub := strings.TrimSuffix(chemin, ".json") + ".publique.txt"
	if err := os.WriteFile(pub, []byte(f.Publique+"\n"), 0o644); err != nil { // #nosec G306 G703 -- clé publique, chemin choisi par l'utilisateur
		return fmt.Errorf("clé créée (%s), mais clé publique pas écrite : %w", chemin, err)
	}
	fmt.Fprintf(sortie, "Clé créée : %s (chiffrée ; gardez-en une copie hors de ce PC, avec la phrase de passe à part).\n", chemin)
	fmt.Fprintf(sortie, "Clé PUBLIQUE (pas un secret) : %s\n", pub)
	fmt.Fprintf(sortie, "Empreinte : %s\n", release.EmpreintePublique(f.Publique))
	return nil
}

// annoncerCle : document « nouvelle clé », signé par la clé actuelle.
func annoncerCle(cheminCle, cheminPublique, dest string, sortie io.Writer, phrase lirePhrase) error {
	brutCle, err := os.ReadFile(cheminCle) // #nosec G304 G703 -- chemin choisi par l'utilisateur
	if err != nil {
		return err
	}
	pub, err := os.ReadFile(cheminPublique) // #nosec G304 G703 -- chemin choisi par l'utilisateur
	if err != nil {
		return err
	}
	cle := strings.TrimSpace(string(pub))
	if _, err := signature.LirePublique(cle); err != nil {
		return fmt.Errorf("%s : %w (fichier .publique.txt attendu)", cheminPublique, err)
	}
	p, err := phrase("Phrase de passe de la clé ACTUELLE : ")
	if err != nil {
		return err
	}
	priv, err := release.LireCle(brutCle, p)
	if err != nil {
		return err
	}
	a, err := signature.SignerAnnonce(priv, cle)
	release.Effacer(priv)
	if err != nil {
		return err
	}
	brut, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if err := os.WriteFile(dest, append(brut, '\n'), 0o644); err != nil { // #nosec G306 G703 -- document public
		return err
	}
	fmt.Fprintf(sortie, "Document écrit : %s (pas un secret), à coller dans l'interface : Mises à jour des agents › Clé publique.\n", dest)
	fmt.Fprintf(sortie, "Empreinte de la nouvelle clé : %s (la même s'affiche dans l'interface)\n", release.EmpreintePublique(cle))
	return nil
}

// signerDouble : nouvelles signatures d'un manifeste, écrites à côté.
func signerDouble(cheminCle, cheminManifeste, cheminBinaire string, sortie io.Writer, phrase lirePhrase) error {
	base, ok := strings.CutSuffix(cheminManifeste, ".manifeste.json")
	if !ok {
		return errors.New("fichier .manifeste.json attendu")
	}
	brutCle, err := os.ReadFile(cheminCle) // #nosec G304 G703 -- chemin choisi par l'utilisateur
	if err != nil {
		return err
	}
	m, err := lireManifeste(cheminManifeste)
	if err != nil {
		return err
	}
	var binaire []byte
	if cheminBinaire != "" {
		if binaire, err = os.ReadFile(cheminBinaire); err != nil { // #nosec G304 G703 -- chemin choisi par l'utilisateur
			return err
		}
	}
	p, err := phrase("Phrase de passe de la clé : ")
	if err != nil {
		return err
	}
	k, err := release.LireCleDouble(brutCle, p)
	if err != nil {
		return err
	}
	if err := release.SignerDouble(k, m, binaire); err != nil {
		return err
	}
	brut, err := json.MarshalIndent(m.Signatures, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(base+signature.Suffixe, append(brut, '\n'), 0o644); err != nil { // #nosec G306 G703 -- signatures publiques
		return err
	}
	fmt.Fprintf(sortie, "Signatures écrites : %s\n  %s, version %s, %s\n", base+signature.Suffixe, m.ProduitEffectif(), m.Version, m.Architecture)
	return nil
}

func lireManifeste(chemin string) (*protocole.Manifeste, error) {
	brut, err := os.ReadFile(chemin) // #nosec G304 G703 -- chemin choisi par l'utilisateur
	if err != nil {
		return nil, err
	}
	var m protocole.Manifeste
	dec := json.NewDecoder(bytes.NewReader(brut))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("manifeste illisible : %w", err)
	}
	return &m, nil
}

// ecrireCle : phrase demandée deux fois, clé créée et écrite.
func ecrireCle(chemin string, phrase lirePhrase, nouvelle func([]byte) (*release.FichierCle, error)) (*release.FichierCle, error) {
	if _, err := os.Stat(chemin); err == nil { // #nosec G703 -- chemin tapé par l'utilisateur sur son propre poste
		return nil, fmt.Errorf("%s existe déjà : jamais écrasé (une clé perdue ne se retrouve pas)", chemin)
	}
	p1, err := phrase("Phrase de passe (12 caractères minimum) : ")
	if err != nil {
		return nil, err
	}
	p2, err := phrase("La même, encore une fois : ")
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(p1, p2) {
		return nil, errors.New("les deux phrases sont différentes")
	}
	f, err := nouvelle(p1)
	if err != nil {
		return nil, err
	}
	brut, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return nil, err
	}
	// O_EXCL : jamais d'écrasement, même en cas de course.
	fd, err := os.OpenFile(chemin, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 G703 -- chemin choisi par l'utilisateur
	if err != nil {
		return nil, err
	}
	if _, err := fd.Write(append(brut, '\n')); err != nil {
		return nil, errors.Join(err, fd.Close())
	}
	if err := fd.Close(); err != nil {
		return nil, err
	}
	return f, nil
}

func signer(cheminCle, cheminBinaire, produit, ver, arch string, retour bool, sortie io.Writer, phrase lirePhrase) error {
	brutCle, err := os.ReadFile(cheminCle) // #nosec G304 G703 -- chemin choisi par l'utilisateur
	if err != nil {
		return err
	}
	binaire, err := os.ReadFile(cheminBinaire) // #nosec G304 G703 -- chemin choisi par l'utilisateur
	if err != nil {
		return err
	}
	p, err := phrase("Phrase de passe de la clé : ")
	if err != nil {
		return err
	}
	priv, err := release.LireCle(brutCle, p)
	if err != nil {
		return err
	}
	m, err := release.Signer(priv, binaire, produit, ver, arch, retour)
	release.Effacer(priv)
	if err != nil {
		return err
	}
	brut, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	chemin := cheminBinaire + ".manifeste.json"
	if err := os.WriteFile(chemin, append(brut, '\n'), 0o644); err != nil { // #nosec G306 G703 -- manifeste public
		return err
	}
	fmt.Fprintf(sortie, "Manifeste écrit : %s\n  %s, version %s, %s, %d octets, SHA-256 %s", chemin, m.ProduitEffectif(), m.Version, m.Architecture, m.Taille, m.SHA256)
	if m.RetourAutorise {
		fmt.Fprintf(sortie, "\n  RETOUR ARRIÈRE AUTORISÉ jusqu'au %s : les agents plus récents l'accepteront aussi, jusqu'à cette date",
			time.Unix(m.RetourJusqua, 0).Local().Format("02/01/2006 15:04"))
	}
	fmt.Fprintln(sortie)
	return nil
}

// signerImage : manifeste signé de l'image du serveur (SPEC § 102), écrit
// dans dest (refusé s'il existe : on ne remplace pas un manifeste publié).
func signerImage(cheminCle, empreinte, ver, dest string, sortie io.Writer, phrase lirePhrase) error {
	brutCle, err := os.ReadFile(cheminCle) // #nosec G304 G703 -- chemin choisi par l'utilisateur
	if err != nil {
		return err
	}
	p, err := phrase("Phrase de passe de la clé : ")
	if err != nil {
		return err
	}
	priv, err := release.LireCle(brutCle, p)
	if err != nil {
		return err
	}
	m, err := release.SignerImage(priv, empreinte, ver)
	release.Effacer(priv)
	if err != nil {
		return err
	}
	brut, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) // #nosec G302 G304 G703 -- manifeste public, chemin choisi par l'utilisateur
	if err != nil {
		return err
	}
	if _, err := f.Write(append(brut, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Fprintf(sortie, "Manifeste écrit : %s\n  image du serveur, version %s, %s\n", dest, m.Version, empreinte)
	return nil
}

func verifier(cheminManifeste, cheminBinaire, publique string, sortie io.Writer) error {
	m, err := lireManifeste(cheminManifeste)
	if err != nil {
		return err
	}
	if signature.EstDouble(publique) {
		brut, err := os.ReadFile(strings.TrimSuffix(cheminManifeste, ".manifeste.json") + signature.Suffixe) // #nosec G304 G703 -- chemin choisi par l'utilisateur
		if err != nil {
			return err
		}
		if m.Signatures, err = signature.Lire(brut); err != nil {
			return err
		}
	}
	binaire, err := os.ReadFile(cheminBinaire) // #nosec G304 G703 -- chemin choisi par l'utilisateur
	if err != nil {
		return err
	}
	if err := release.Verifier(m, binaire, publique); err != nil {
		return err
	}
	fmt.Fprintf(sortie, "OK : %s version %s (%s) signée par cette clé.\n", m.ProduitEffectif(), m.Version, m.Architecture)
	return nil
}

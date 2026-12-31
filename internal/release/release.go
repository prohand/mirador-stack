// SPDX-License-Identifier: GPL-3.0-or-later

// Package release : signature des versions de mirador-agent, sur le poste de
// l'utilisateur (Windows), jamais sur le serveur (SPEC.md § 6.8 et § 16.2).
//
// La clé privée Ed25519 n'existe en clair qu'en mémoire, le temps d'une
// signature. Sur le disque, elle est chiffrée par une phrase de passe :
//
//	clé de chiffrement = Argon2id(phrase, sel aléatoire)   (lent et gourmand en mémoire :
//	                                                        une phrase volée se devine mal)
//	fichier            = AES-256-GCM(clé, graine Ed25519)  (toute modification est détectée)
package release

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"debug/elf"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"golang.org/x/crypto/argon2"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/signature"
)

// FormatCle : version du format du fichier de clé.
const FormatCle = "mirador-cle-privee-v1"

// Paramètres Argon2id (recommandation RFC 9106, 2e choix : 3 passes, 256 Mio).
// ~1 s sur un PC de bureau, une fois par signature. Variables pour que les
// tests puissent aller plus vite ; jamais modifiées par le programme.
var (
	argonTemps   uint32 = 3
	argonMemoire uint32 = 256 * 1024 // Kio
	argonFils    uint8  = 4
)

// LongueurMinPhrase : en dessous, la phrase de passe est refusée.
const LongueurMinPhrase = 12

// FichierCle : contenu du fichier (JSON). Rien de secret en clair.
type FichierCle struct {
	Format     string `json:"format"`
	KDF        string `json:"kdf"`
	Temps      uint32 `json:"temps"`
	MemoireKio uint32 `json:"memoire_kio"`
	Fils       uint8  `json:"fils"`
	Sel        string `json:"sel"`
	Nonce      string `json:"nonce"`
	Chiffre    string `json:"chiffre"`
	Publique   string `json:"publique"` // base64, à coller dans l'interface (Mises à jour des agents)
}

// ErrPhrase : phrase de passe fausse ou fichier modifié (impossible de
// distinguer les deux, c'est voulu).
var ErrPhrase = errors.New("phrase de passe incorrecte ou fichier de clé modifié")

// NouvelleCle crée une paire de clés et renvoie le fichier chiffré.
func NouvelleCle(phrase []byte) (*FichierCle, error) {
	if len([]rune(string(phrase))) < LongueurMinPhrase {
		return nil, fmt.Errorf("phrase de passe trop courte (%d caractères minimum)", LongueurMinPhrase)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	graine := priv.Seed()
	defer effacer(graine)
	defer effacer(priv)
	return chiffrerCle(FormatCle, phrase, graine, base64.StdEncoding.EncodeToString(pub))
}

// chiffrerCle : fichier de clé, secret chiffré par la phrase de passe.
func chiffrerCle(format string, phrase, secret []byte, publique string) (*FichierCle, error) {
	f := &FichierCle{Format: format, KDF: "argon2id", Temps: argonTemps, MemoireKio: argonMemoire, Fils: argonFils, Publique: publique}
	sel := make([]byte, 16)
	nonce := make([]byte, 12)
	if _, err := rand.Read(sel); err != nil {
		return nil, err
	}
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	aead, err := chiffreur(phrase, sel, f.Temps, f.MemoireKio, f.Fils)
	if err != nil {
		return nil, err
	}
	f.Sel = base64.StdEncoding.EncodeToString(sel)
	f.Nonce = base64.StdEncoding.EncodeToString(nonce)
	f.Chiffre = base64.StdEncoding.EncodeToString(aead.Seal(nil, nonce, secret, f.donneesAssociees()))
	return f, nil
}

// donneesAssociees : la clé publique et les paramètres sont liés au chiffré :
// les changer dans le fichier fait échouer le déchiffrement.
func (f *FichierCle) donneesAssociees() []byte {
	return fmt.Appendf(nil, "%s|%s|%d|%d|%d|%s", f.Format, f.KDF, f.Temps, f.MemoireKio, f.Fils, f.Publique)
}

func chiffreur(phrase, sel []byte, temps, memoire uint32, fils uint8) (cipher.AEAD, error) {
	cle := argon2.IDKey(phrase, sel, temps, memoire, fils, 32)
	defer effacer(cle)
	bloc, err := aes.NewCipher(cle)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(bloc)
}

// LireCle déchiffre le fichier. La clé privée renvoyée doit être effacée par
// l'appelant (Effacer) dès la signature faite.
func LireCle(brut, phrase []byte) (ed25519.PrivateKey, error) {
	graine, publique, err := dechiffrerCle(FormatCle, brut, phrase)
	if err != nil {
		return nil, err
	}
	pub, err := base64.StdEncoding.DecodeString(publique)
	if err != nil || len(pub) != ed25519.PublicKeySize || len(graine) != ed25519.SeedSize {
		return nil, errors.New("fichier de clé abîmé")
	}
	defer effacer(graine)
	priv := ed25519.NewKeyFromSeed(graine)
	if !bytes.Equal(priv.Public().(ed25519.PublicKey), pub) {
		Effacer(priv)
		return nil, ErrPhrase
	}
	return priv, nil
}

// dechiffrerCle : secret et clé publique d'un fichier de ce format.
func dechiffrerCle(format string, brut, phrase []byte) (secret []byte, publique string, err error) {
	var f FichierCle
	dec := json.NewDecoder(bytes.NewReader(brut))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, "", fmt.Errorf("fichier de clé illisible : %w", err)
	}
	switch {
	case f.Format == format && f.KDF == "argon2id":
	case f.Format == FormatCleDouble:
		return nil, "", errors.New("c'est une clé double : commande « signer-double »")
	case f.Format == FormatCle:
		return nil, "", errors.New("c'est l'ancienne clé (Ed25519) : commande « signer »")
	default:
		return nil, "", errors.New("format de fichier de clé inconnu")
	}
	// Bornes : un fichier modifié ne doit pas faire consommer 100 Go de mémoire.
	if f.Temps < 1 || f.Temps > 20 || f.MemoireKio < 64*1024 || f.MemoireKio > 4*1024*1024 || f.Fils < 1 || f.Fils > 16 {
		return nil, "", errors.New("paramètres Argon2id hors bornes")
	}
	sel, err1 := base64.StdEncoding.DecodeString(f.Sel)
	nonce, err2 := base64.StdEncoding.DecodeString(f.Nonce)
	chiffre, err3 := base64.StdEncoding.DecodeString(f.Chiffre)
	if err := errors.Join(err1, err2, err3); err != nil || len(sel) != 16 || len(nonce) != 12 {
		return nil, "", errors.New("fichier de clé abîmé")
	}
	aead, err := chiffreur(phrase, sel, f.Temps, f.MemoireKio, f.Fils)
	if err != nil {
		return nil, "", err
	}
	if secret, err = aead.Open(nil, nonce, chiffre, f.donneesAssociees()); err != nil {
		return nil, "", ErrPhrase
	}
	return secret, f.Publique, nil
}

// Effacer met la clé privée à zéro (au mieux : Go peut en avoir copié des
// morceaux ailleurs en mémoire).
func Effacer(priv ed25519.PrivateKey) { effacer(priv) }

func effacer(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

var formatVersion = regexp.MustCompile(`^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}$`)

// machinesELF : architecture annoncée → type de machine du binaire Linux.
var machinesELF = map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64, "arm": elf.EM_ARM}

// TailleMax : même limite que l'agent.
const TailleMax = 64 << 20

// ProduitMajServeur : mirador-maj-serveur (outil root du VPS, SPEC § 102).
// Même format de manifeste que l'agent ; seul le nom du produit change dans
// le message signé. Vérifié par deploy/serveur/installer-maj-serveur.sh
// (openssl, sans Go). L'agent, le collecteur et le serveur refusent ce
// manifeste (produit différent). Jamais de retour arrière pour ce produit.
const ProduitMajServeur = "mirador-maj-serveur"

// Signer fabrique le manifeste signé d'un binaire. Le binaire doit être un
// exécutable Linux de l'architecture annoncée (évite de signer le mauvais
// fichier).
func Signer(priv ed25519.PrivateKey, binaire []byte, produit, version, arch string, retourAutorise bool) (*protocole.Manifeste, error) {
	if produit != protocole.ProduitAgent && produit != protocole.ProduitCollecteur && produit != ProduitMajServeur {
		return nil, fmt.Errorf("produit %q inconnu (%s, %s ou %s)", produit, protocole.ProduitAgent, protocole.ProduitCollecteur, ProduitMajServeur)
	}
	if produit == ProduitMajServeur && retourAutorise {
		return nil, errors.New("pas de retour arrière pour mirador-maj-serveur")
	}
	if !formatVersion.MatchString(version) {
		return nil, fmt.Errorf("version %q invalide (attendu 1.2.3)", version)
	}
	machine, ok := machinesELF[arch]
	if !ok {
		return nil, fmt.Errorf("architecture %q inconnue (amd64, arm64 ou arm)", arch)
	}
	if len(binaire) == 0 || len(binaire) > TailleMax {
		return nil, errors.New("binaire vide ou trop gros")
	}
	e, err := elf.NewFile(bytes.NewReader(binaire))
	if err != nil {
		return nil, errors.New("ce fichier n'est pas un exécutable Linux")
	}
	if e.Machine != machine || e.Type != elf.ET_EXEC && e.Type != elf.ET_DYN {
		return nil, fmt.Errorf("exécutable pour %s, pas pour %s", e.Machine, arch)
	}
	h := sha256.Sum256(binaire)
	if produit == protocole.ProduitAgent {
		produit = "" // manifestes de l'agent : sans champ (agents déjà installés)
	}
	m := &protocole.Manifeste{Produit: produit, Version: version, Architecture: arch, SHA256: hex.EncodeToString(h[:]),
		Taille: int64(len(binaire)), RetourAutorise: retourAutorise}
	if retourAutorise {
		// Autorisation limitée dans le temps (relecture du 21/11).
		m.RetourJusqua = time.Now().Add(DureeRetour).Unix()
	}
	m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, m.MessageSigne()))
	return m, nil
}

// DureeRetour : durée de validité d'un manifeste « retour autorisé ».
var DureeRetour = 7 * 24 * time.Hour

// formatEmpreinteImage : empreinte d'une image Docker (« sha256: » + 64 hex).
var formatEmpreinteImage = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// SignerImage fabrique le manifeste signé de l'image Docker du serveur
// (SPEC § 102) : la version et l'empreinte de l'image publiée par la CI.
// mirador-maj-serveur (VPS) ne télécharge l'image que par cette empreinte.
func SignerImage(priv ed25519.PrivateKey, empreinte, version string) (*protocole.Manifeste, error) {
	if !formatVersion.MatchString(version) {
		return nil, fmt.Errorf("version %q invalide (attendu 1.2.3)", version)
	}
	if !formatEmpreinteImage.MatchString(empreinte) {
		return nil, fmt.Errorf("empreinte %q invalide (attendu sha256:<64 caractères hexadécimaux>)", empreinte)
	}
	m := &protocole.Manifeste{Produit: protocole.ProduitImageServeur, Version: version, Architecture: "amd64",
		SHA256: empreinte[len("sha256:"):]}
	m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, m.MessageSigne()))
	return m, nil
}

// VerifierImage contrôle le manifeste d'une image du serveur : produit,
// version attendue, empreinte bien formée, signature d'une des clés.
// Renvoie l'empreinte « sha256:… » à télécharger.
func VerifierImage(m *protocole.Manifeste, version string, publiques []string) (string, error) {
	if m.Produit != protocole.ProduitImageServeur || m.Architecture != "amd64" || m.Taille != 0 || m.RetourAutorise {
		return "", errors.New("ce manifeste ne décrit pas l'image du serveur")
	}
	if m.Version != version {
		return "", fmt.Errorf("manifeste de la version %s, pas %s", m.Version, version)
	}
	empreinte := "sha256:" + m.SHA256
	if !formatEmpreinteImage.MatchString(empreinte) {
		return "", errors.New("empreinte d'image invalide")
	}
	if err := verifierUneCle(m, publiques); err != nil {
		return "", err
	}
	return empreinte, nil
}

// verifierUneCle : manifeste signé par une de ces clés. Comme l'agent, une clé
// double connue exige ses deux signatures (SPEC § 578).
func verifierUneCle(m *protocole.Manifeste, publiques []string) error {
	faux := errors.New("signature invalide (aucune clé publique réglée ne correspond)")
	double := false
	for _, p := range publiques {
		if !signature.EstDouble(p) {
			continue
		}
		double = true
		k, err := signature.LirePublique(p)
		if err == nil {
			err = k.Verifier(m.MessageSigne(), m.Signatures)
		}
		if err == nil {
			return nil
		}
		faux = err
	}
	if double {
		return faux
	}
	sig, err := base64.StdEncoding.DecodeString(m.Signature)
	if err != nil {
		return errors.New("signature invalide")
	}
	for _, p := range publiques {
		pub, err := base64.StdEncoding.DecodeString(p)
		if err == nil && len(pub) == ed25519.PublicKeySize && ed25519.Verify(pub, m.MessageSigne(), sig) {
			return nil
		}
	}
	return faux
}

// Verifier contrôle un manifeste et son binaire avec une clé publique.
func Verifier(m *protocole.Manifeste, binaire []byte, publique string) error {
	if err := verifierUneCle(m, []string{publique}); err != nil {
		return err
	}
	return memeBinaire(m, binaire)
}

// memeBinaire : le binaire est bien celui du manifeste.
func memeBinaire(m *protocole.Manifeste, binaire []byte) error {
	h := sha256.Sum256(binaire)
	if hex.EncodeToString(h[:]) != m.SHA256 || int64(len(binaire)) != m.Taille {
		return errors.New("le binaire ne correspond pas au manifeste")
	}
	return nil
}

// EmpreintePublique : 16 premiers caractères hexadécimaux du SHA-256 de la
// clé publique (octets bruts) ; même calcul que l'interface et le script
// d'installation, pour comparer d'un coup d'œil.
func EmpreintePublique(b64 string) string {
	k, err := signature.Octets(b64)
	if err != nil {
		return "?"
	}
	h := sha256.Sum256(k)
	return hex.EncodeToString(h[:])[:16]
}

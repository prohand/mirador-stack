# SPDX-License-Identifier: GPL-3.0-or-later
#
# mirador-agent-install.ps1 - installation de mirador-agent sous Windows
#
# Installe l'agent comme service Windows (SPEC § 168) :
#   - binaire dans %ProgramFiles%\mirador-agent (modifiable par les
#     administrateurs seulement) ;
#   - configuration dans %ProgramData%\mirador-agent, état (token, tampon,
#     journal agent.log) dans %ProgramData%\mirador-agent\donnees ;
#   - service « mirador-agent » sous le compte virtuel NT SERVICE\mirador-agent
#     (aucun mot de passe, aucun droit d'administrateur), démarrage
#     automatique différé, relancé en cas d'échec.
#
# L'agent n'ouvre aucun port et n'exécute aucun ordre reçu.
#
# Usage (PowerShell en administrateur) :
#   .\mirador-agent-install.ps1 -Serveur https://mirador.example.org -Jeton mirador_enrol_...
#   $env:MIRADOR_JETON = 'mirador_enrol_...'; .\mirador-agent-install.ps1 -Serveur https://...
#       (jeton par variable : absent de l'historique des commandes)
#   .\mirador-agent-install.ps1 -Serveur https://... -Jeton ... -Binaire .\mirador-agent-windows-amd64.exe
#       (binaire déjà téléchargé, par exemple depuis la page des versions)
#   .\mirador-agent-install.ps1 -Desinstaller [-Purger]
#
# Options :
#   -Serveur URL        adresse de mirador-server (https://...)        OBLIGATOIRE
#   -Jeton VALEUR       jeton d'enrôlement à usage unique (interface : Machines >
#                       Ajouter) ; sinon $env:MIRADOR_JETON. Inutile si la
#                       machine est déjà enrôlée (token présent).
#   -Nom NOM            nom de la machine (défaut : nom de l'ordinateur, en minuscules)
#   -Site NOM, -Environnement NOM
#                       étiquettes proposées (sinon choisies dans l'interface)
#   -Binaire FICHIER    exécutable à installer au lieu de le télécharger
#   -Sha256 EMPREINTE   empreinte SHA-256 attendue du binaire (fichier
#                       SHA256SUMS de la version) : refus si elle diffère
#   -SansLogs           ne pas envoyer les journaux d'événements
#   -SansMetriques      ne pas envoyer les métriques de la machine
#   -AvecLogs, -AvecMetriques
#                       l'inverse : sans aucune de ces options, le choix fait à
#                       l'installation est gardé quand le script est relancé
#   -Ca FICHIER         autorité de certification interne (PEM) du serveur, pour
#                       l'agent (copiée dans %ProgramData%\mirador-agent\ca.pem,
#                       MIRADOR_CA). Le téléchargement de ce script passe par
#                       Windows : l'autorité doit aussi être dans le magasin de
#                       Windows (GPO), sinon utiliser -Binaire.
#   -Proxy URL          proxy HTTP(S) sortant (http://hôte:port, https://, socks5://,
#                       identifiant facultatif : http://utilisateur:mdp@hôte:port),
#                       ou « direct » : pour le téléchargement et pour l'agent
#                       (MIRADOR_PROXY), gardé d'une installation à l'autre. Le
#                       service ne voit pas le proxy de l'utilisateur ni celui
#                       de WinHTTP : c'est ce réglage qui compte.
#   -Desinstaller       arrêter et retirer le service et le binaire
#   -Purger             avec -Desinstaller : effacer aussi configuration et état
#   -Langue fr|en       langue des messages (défaut : français si Windows est en
#                       français, anglais sinon)
#
# Rejouable : relancer le script garde le token et les réglages en place, y
# compris ceux ajoutés à la main dans agent.conf (ils sont cités).
#
# Vérification du binaire : Windows PowerShell 5.1 ne sait pas vérifier une
# signature Ed25519. Le binaire téléchargé est comparé à l'empreinte envoyée
# par le serveur (même connexion HTTPS) et, si -Sha256 est donné, à celle
# publiée avec la version. Voir docs/en/windows.md.

[CmdletBinding()]
param(
    [string]$Serveur,
    [string]$Jeton = $env:MIRADOR_JETON,
    [string]$Nom,
    [string]$Site,
    [string]$Environnement,
    [string]$Binaire,
    [string]$Sha256,
    [switch]$SansLogs,
    [switch]$SansMetriques,
    [switch]$AvecLogs,
    [switch]$AvecMetriques,
    [string]$Ca,
    [string]$Proxy,
    [switch]$Desinstaller,
    [switch]$Purger,
    [string]$Langue
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue' # téléchargement bien plus rapide sous PowerShell 5.1
Set-StrictMode -Version 3

$NomService = 'mirador-agent'
$DossierProgramme = Join-Path $env:ProgramFiles 'mirador-agent'
$Exe = Join-Path $DossierProgramme 'mirador-agent.exe'
$DossierConfig = Join-Path $env:ProgramData 'mirador-agent'
$DossierEtat = Join-Path $DossierConfig 'donnees'
$Config = Join-Path $DossierConfig 'agent.conf'
$FormatNom = '^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$'

function M([string]$fr, [string]$en) {
    # Texte dans la langue choisie (voir $Langue plus bas).
    if ($Langue -eq 'fr') { return $fr } else { return $en }
}

function Arreter([string]$message) {
    Write-Host "$(M 'ERREUR :' 'ERROR:') $message" -ForegroundColor Red
    exit 1
}

# Langue des messages : français si Windows est en français, anglais sinon ;
# -Langue fr|en l'impose.
$LangueDemandee = $Langue
if ((Get-UICulture).TwoLetterISOLanguageName -eq 'fr') { $Langue = 'fr' } else { $Langue = 'en' }
if ($LangueDemandee) {
    if ($LangueDemandee -notin @('fr', 'en')) { Arreter (M '-Langue : fr ou en' '-Langue: fr or en') }
    $Langue = $LangueDemandee.ToLowerInvariant()
}

function Ecrire-SansBOM([string]$chemin, [string]$texte) {
    # UTF-8 sans BOM, fins de ligne « \n » (lu par l'agent comme sous Linux).
    [IO.File]::WriteAllText($chemin, $texte.Replace("`r`n", "`n"), (New-Object Text.UTF8Encoding $false))
}

function Lire-Config {
    # Configuration en place, en un seul texte (vide : aucune).
    if (-not (Test-Path -LiteralPath $Config)) { return '' }
    return [string](Get-Content -LiteralPath $Config -Raw)
}

function Valeur-Config([string]$cle) {
    # Valeur d'une clé de la configuration en place (réinstallation), lue une
    # seule fois au début : voir le contrôle après « -service installer ».
    foreach ($ligne in $ConfigLue -split "`r?`n") {
        if ($ligne -match "^$cle=(.*)$") { return $Matches[1].Trim() }
    }
    return ''
}

function Reglages-Repris([string[]]$nouvelles) {
    # Réglages « MIRADOR_... » posés à la main dans la configuration en place
    # et que ce script n'écrit pas (MIRADOR_CHECKS=non...) : relancer le
    # script les effaçait. Jamais un token ni un jeton, ni les clés gérées
    # ici par une option.
    $vues = @{}
    foreach ($c in 'MIRADOR_SITE', 'MIRADOR_ENV', 'MIRADOR_CA', 'MIRADOR_PROXY', 'MIRADOR_URL_METRIQUES', 'MIRADOR_URL_LOGS') { $vues[$c] = $true }
    foreach ($ligne in $nouvelles) {
        if ($ligne -cmatch '^(MIRADOR_[A-Z0-9_]+)=') { $vues[$Matches[1]] = $true }
    }
    if (-not (Test-Path -LiteralPath $Config)) { return }
    foreach ($ligne in Get-Content -LiteralPath $Config -Encoding UTF8) {
        if (-not ($ligne -cmatch '^\s*(MIRADOR_[A-Z0-9_]+)\s*=(.*)$')) { continue }
        $c = $Matches[1]
        $v = $Matches[2].Trim()
        if ($vues.ContainsKey($c) -or $c -cmatch 'TOKEN|JETON') { continue }
        $vues[$c] = $true
        "$c=$v"
    }
}

function Noms-Reglages([string[]]$reglages) {
    # Leurs noms, avec la valeur pour « oui » et « non » seulement.
    ($reglages | ForEach-Object { if ($_ -cmatch '=(oui|non)$') { $_ } else { $_.Split('=')[0] } }) -join ' '
}

# --- Droits ---------------------------------------------------------------------------------
$identite = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
if (-not $identite.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    Arreter (M 'lancer PowerShell en administrateur' 'run PowerShell as administrator')
}

# --- Désinstallation ------------------------------------------------------------------------
if ($Desinstaller) {
    if (Test-Path -LiteralPath $Exe) {
        & $Exe -service desinstaller
        if ($LASTEXITCODE -ne 0) { Arreter (M 'le service ne peut pas être retiré' 'the service cannot be removed') }
    }
    if (Test-Path -LiteralPath $DossierProgramme) { Remove-Item -LiteralPath $DossierProgramme -Recurse -Force }
    if ($Purger -and (Test-Path -LiteralPath $DossierConfig)) {
        Remove-Item -LiteralPath $DossierConfig -Recurse -Force
        Write-Host (M 'Configuration et état effacés (la machine doit être retirée dans l''interface).' 'Configuration and state deleted (also remove the machine in the web interface).')
    }
    Write-Host (M 'mirador-agent désinstallé.' 'mirador-agent uninstalled.')
    exit 0
}

# --- Contrôles ------------------------------------------------------------------------------
if (-not $Serveur) { Arreter (M '-Serveur est obligatoire (https://...)' '-Serveur is required (https://...)') }
$Serveur = $Serveur.TrimEnd('/')
if ($Serveur -notmatch '^https://[A-Za-z0-9.-]+(:[0-9]{1,5})?(/[A-Za-z0-9._~/-]*)?$') {
    Arreter (M '-Serveur doit être une adresse https:// (sans espace ni paramètre)' '-Serveur must be an https:// address (no spaces or parameters)')
}
if ($Jeton -and $Jeton -notmatch '^[A-Za-z0-9_-]{20,256}$') { Arreter (M 'jeton mal formé' 'malformed enrolment token') }
if ($Sha256 -and $Sha256 -notmatch '^[0-9A-Fa-f]{64}$') { Arreter (M '-Sha256 : 64 caractères hexadécimaux' '-Sha256: 64 hexadecimal characters') }
$ConfigLue = Lire-Config
if (-not $Nom) { $Nom = Valeur-Config 'MIRADOR_NOM' }
if (-not $Nom) { $Nom = $env:COMPUTERNAME.ToLowerInvariant() }
if ($Nom -notmatch $FormatNom) { Arreter (M "nom de machine invalide : $Nom (-Nom pour le choisir)" "invalid machine name: $Nom (use -Nom to choose one)") }
if (-not $Site) { $Site = Valeur-Config 'MIRADOR_SITE' }
if (-not $Environnement) { $Environnement = Valeur-Config 'MIRADOR_ENV' }
$CaEnPlace = Join-Path $DossierConfig 'ca.pem'
if (-not $Ca -and (Valeur-Config 'MIRADOR_CA')) { $Ca = $CaEnPlace } # gardée d'une installation à l'autre
if ($Ca) {
    if (-not (Test-Path -LiteralPath $Ca -PathType Leaf) -or -not (Select-String -LiteralPath $Ca -SimpleMatch '-----BEGIN CERTIFICATE-----' -Quiet)) {
        Arreter (M "-Ca : $Ca n'est pas un fichier PEM lisible" "-Ca: $Ca is not a readable PEM file")
    }
    $Ca = (Resolve-Path -LiteralPath $Ca).Path
}
# Proxy sortant (SPEC § 174) : même forme que celle acceptée par l'agent ;
# jamais affiché (il peut contenir un mot de passe).
if (-not $Proxy) { $Proxy = Valeur-Config 'MIRADOR_PROXY' }
if ($Proxy -and $Proxy -notin @('direct', 'aucun', 'none') -and
    $Proxy -notmatch '^(https?|socks5)://([^/@\s"]+@)?([A-Za-z0-9.-]+|\[[0-9A-Fa-f:.]+\]):[0-9]{1,5}/?$') {
    Arreter (M '-Proxy : http://hôte:port (ou https://, socks5://), ou « direct »' '-Proxy: http://host:port (or https://, socks5://), or "direct"')
}
foreach ($e in @($Site, $Environnement)) {
    if ($e -and $e -notmatch $FormatNom) { Arreter (M "étiquette invalide : $e" "invalid label: $e") }
}
# Logs et métriques : option donnée, sinon choix déjà en place, sinon oui
# (bug n° 24 du 25/12 : relancer le script renvoyait les logs malgré -SansLogs).
if ($SansLogs -and $AvecLogs) { Arreter (M '-SansLogs et -AvecLogs : l''un ou l''autre' '-SansLogs and -AvecLogs: use one or the other') }
if ($SansMetriques -and $AvecMetriques) { Arreter (M '-SansMetriques et -AvecMetriques : l''un ou l''autre' '-SansMetriques and -AvecMetriques: use one or the other') }
$logs = 'oui'
if ($SansLogs -or (-not $AvecLogs -and (Valeur-Config 'MIRADOR_JOURNAL') -eq 'non')) { $logs = 'non' }
$metriques = 'oui'
if ($SansMetriques -or (-not $AvecMetriques -and (Valeur-Config 'MIRADOR_METRIQUES') -eq 'non')) { $metriques = 'non' }
$tokenPresent = Test-Path -LiteralPath (Join-Path $DossierEtat 'token')
if (-not $Jeton -and -not $tokenPresent) {
    Arreter (M 'jeton d''enrôlement requis (-Jeton ou $env:MIRADOR_JETON) : interface, Machines > Ajouter' 'enrolment token required (-Jeton or $env:MIRADOR_JETON): web interface, Machines > Add')
}

# Architecture : celle du système, même depuis un PowerShell 32 bits.
$arch = $env:PROCESSOR_ARCHITECTURE
if ($env:PROCESSOR_ARCHITEW6432) { $arch = $env:PROCESSOR_ARCHITEW6432 }
switch ($arch) {
    'AMD64' { $arch = 'amd64' }
    'ARM64' { $arch = 'arm64' }
    default { Arreter (M "architecture $arch non prise en charge (amd64 ou arm64)" "architecture $arch not supported (amd64 or arm64)") }
}

# TLS 1.2 et 1.3 (s'il existe : Windows Server 2022, Windows 11).
$protocoles = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
if ([enum]::GetNames([Net.SecurityProtocolType]) -contains 'Tls13') {
    $protocoles = $protocoles -bor [Net.SecurityProtocolType]::Tls13
}
[Net.ServicePointManager]::SecurityProtocol = $protocoles

# --- Binaire --------------------------------------------------------------------------------
$temp = Join-Path $env:TEMP ('mirador-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $temp | Out-Null
# L'agent tournait et ce script l'a arrêté : en cas d'erreur avant la fin, il
# repart (bloc finally), la machine ne reste pas sans supervision (SPEC § 625).
$relancer = $false
try {
    $nouveau = Join-Path $temp 'mirador-agent.exe'
    $attendu = ''
    if ($Binaire) {
        if (-not (Test-Path -LiteralPath $Binaire -PathType Leaf)) { Arreter (M "binaire introuvable : $Binaire" "binary not found: $Binaire") }
        Copy-Item -LiteralPath $Binaire -Destination $nouveau
    } else {
        # Jeton d'enrôlement, ou token de la machine déjà enrôlée.
        $cle = $Jeton
        if (-not $cle) { $cle = (Get-Content -LiteralPath (Join-Path $DossierEtat 'token') -Raw).Trim() }
        $url = "$Serveur/api/agent/v1/install/binary?arch=$arch&systeme=windows"
        # Proxy du téléchargement : celui de -Proxy (identifiant passé à
        # part : Invoke-WebRequest ne le lit pas dans l'adresse).
        $optionsProxy = @{}
        if ($Proxy -in @('direct', 'aucun', 'none')) {
            [System.Net.WebRequest]::DefaultWebProxy = New-Object System.Net.WebProxy
        } elseif ($Proxy -like 'socks5://*') {
            Arreter (M '-Proxy socks5:// : non pris en charge pour le téléchargement (utiliser -Binaire)' '-Proxy socks5://: not supported for the download (use -Binaire)')
        } elseif ($Proxy) {
            $u = [Uri]$Proxy
            $optionsProxy.Proxy = $u.GetLeftPart([UriPartial]::Authority)
            if ($u.UserInfo) {
                $ui = $u.UserInfo.Split(':', 2)
                $mdp = if ($ui.Count -gt 1) { [Uri]::UnescapeDataString($ui[1]) } else { '' }
                $optionsProxy.ProxyCredential = New-Object System.Management.Automation.PSCredential ([Uri]::UnescapeDataString($ui[0]), (ConvertTo-SecureString $mdp -AsPlainText -Force))
            }
        }
        try {
            $r = Invoke-WebRequest -Uri $url -Headers @{ Authorization = "Bearer $cle" } -UseBasicParsing -OutFile $nouveau -PassThru @optionsProxy
        } catch {
            Write-Host (M "Téléchargement impossible : $($_.Exception.Message)" "Download failed: $($_.Exception.Message)")
            Write-Host (M 'Causes possibles : jeton expiré ou déjà utilisé, adresse non autorisée,' 'Possible causes: enrolment token expired or already used, address not allowed,')
            Write-Host (M 'ou serveur en TLS 1.3 seul (non pris en charge par ce Windows) :' 'or server in TLS 1.3 only (not supported by this Windows):')
            Write-Host (M 'activer MIRADOR_TLS_12=oui dans server.conf (TLS 1.2 accepté aussi),' 'set MIRADOR_TLS_12=oui in server.conf (TLS 1.2 accepted too),')
            Write-Host (M 'ou télécharger le binaire de la version et relancer avec -Binaire et -Sha256.' 'or download the binary of the version and run again with -Binaire and -Sha256.')
            exit 1
        }
        $attendu = [string]$r.Headers['X-Mirador-SHA256']
        if (-not $attendu) { Arreter (M 'le serveur n''a pas envoyé l''empreinte du binaire' 'the server did not send the binary fingerprint') }
        Write-Host (M "Version téléchargée : $([string]$r.Headers['X-Mirador-Version'])" "Downloaded version: $([string]$r.Headers['X-Mirador-Version'])")
    }
    $empreinte = (Get-FileHash -Algorithm SHA256 -LiteralPath $nouveau).Hash.ToLowerInvariant()
    if ($attendu -and $empreinte -ne $attendu.ToLowerInvariant()) {
        Arreter (M "empreinte différente de celle annoncée par le serveur ($empreinte)" "fingerprint differs from the one announced by the server ($empreinte)")
    }
    if ($Sha256) {
        if ($empreinte -ne $Sha256.ToLowerInvariant()) { Arreter (M "empreinte différente de -Sha256 ($empreinte)" "fingerprint differs from -Sha256 ($empreinte)") }
        Write-Host (M 'Empreinte conforme à -Sha256.' 'Fingerprint matches -Sha256.')
    } else {
        Write-Host (M "Empreinte SHA-256 : $empreinte" "SHA-256 fingerprint: $empreinte")
        Write-Host (M '(à comparer avec SHA256SUMS de la version, ou relancer avec -Sha256)' '(compare it with SHA256SUMS of the version, or run again with -Sha256)')
    }
    # Contrôle : le binaire se lance et dit sa version.
    $sortie = & $nouveau -version
    if ($LASTEXITCODE -ne 0 -or "$sortie" -notmatch '^mirador-agent ') { Arreter (M 'le binaire ne démarre pas' 'the binary does not start') }

    # --- Mise en place ------------------------------------------------------------------
    $service = Get-Service -Name $NomService -ErrorAction SilentlyContinue
    $tournait = $service -and $service.Status -ne 'Stopped'
    if ($tournait) {
        $relancer = $true
        Stop-Service -Name $NomService -Force
        (Get-Service -Name $NomService).WaitForStatus('Stopped', [TimeSpan]::FromSeconds(30))
    }
    New-Item -ItemType Directory -Path $DossierProgramme -Force | Out-Null
    Copy-Item -LiteralPath $nouveau -Destination $Exe -Force

    # Service, dossiers et droits (l'agent lui-même, en local).
    & $Exe -service installer -config $Config
    if ($LASTEXITCODE -ne 0) { Arreter (M 'installation du service impossible' 'cannot install the service') }
    # Un dossier créé d'avance par un simple utilisateur vient d'être mis de
    # côté : ce qui en a été lu (proxy, choix des logs...) ne vaut rien (SPEC § 435).
    if ($ConfigLue -cne (Lire-Config)) {
        Arreter (M 'la configuration en place ne venait pas d''un administrateur : mise de côté (dossier mirador-agent.suspect-...). Vérifier, puis relancer ce script.' 'the existing configuration did not come from an administrator: set aside (mirador-agent.suspect-... folder). Check it, then run this script again.')
    }
    $tokenPresent = Test-Path -LiteralPath (Join-Path $DossierEtat 'token')
    if (-not $Jeton -and -not $tokenPresent) {
        Arreter (M 'jeton d''enrôlement requis (-Jeton)' 'enrolment token required (-Jeton)')
    }

    $lignes = @(
        '# agent.conf - généré par mirador-agent-install.ps1 (mode mirador-server)',
        '# Format CLE=valeur. Une clé inconnue empêche le démarrage (sécurité).',
        '# Le token est dans donnees\token, jamais ici. Les autres réglages viennent',
        '# de l''interface de Mirador (configuration distante).',
        '',
        "MIRADOR_NOM=$Nom"
    )
    if ($Site) { $lignes += "MIRADOR_SITE=$Site" }
    if ($Environnement) { $lignes += "MIRADOR_ENV=$Environnement" }
    $lignes += "MIRADOR_SERVEUR=$Serveur"
    if ($Ca) {
        if ($Ca -ne $CaEnPlace) { Copy-Item -LiteralPath $Ca -Destination $CaEnPlace -Force }
        $lignes += "MIRADOR_CA=$CaEnPlace"
    }
    if ($Proxy) { $lignes += "MIRADOR_PROXY=$Proxy" }
    $lignes += "MIRADOR_METRIQUES=$metriques"
    $lignes += "MIRADOR_JOURNAL=$logs"
    $repris = @(Reglages-Repris $lignes)
    if ($Jeton -and -not $tokenPresent) {
        Ecrire-SansBOM (Join-Path $DossierEtat 'jeton') ($Jeton + "`n")
    }

    # Un réglage repris que cette version ne connaît pas est retiré (et cité) :
    # une clé inconnue empêche le démarrage. La nouvelle configuration ne
    # remplace l'ancienne qu'une fois acceptée (essai dans agent.conf.tmp, même
    # dossier, donc mêmes droits).
    $essai = "$Config.tmp"
    while ($true) {
        $texte = $lignes
        if ($repris.Count -gt 0) {
            $texte = $lignes + @('', '# Réglages posés à la main, repris de la configuration précédente.') + $repris
        }
        $contenu = ($texte -join "`n") + "`n"
        Ecrire-SansBOM $essai $contenu
        # PowerShell 5.1 : la sortie d'erreur d'un programme, une fois lue,
        # arrêterait le script (« Stop »).
        $ErrorActionPreference = 'Continue'
        $sortie = (& $Exe -verifier -config $essai 2>&1 | ForEach-Object { "$_" }) -join "`n"
        $code = $LASTEXITCODE
        $ErrorActionPreference = 'Stop'
        Write-Host $sortie
        if ($code -eq 0) { break }
        $inconnue = ''
        if ($sortie -cmatch 'inconnue "(MIRADOR_[A-Z0-9_]+)"') { $inconnue = $Matches[1] }
        $reste = @($repris | Where-Object { $_.Split('=')[0] -cne $inconnue })
        if (-not $inconnue -or $reste.Count -eq $repris.Count) {
            Remove-Item -LiteralPath $essai -Force
            Arreter (M 'configuration refusée par l''agent (voir ci-dessus)' 'configuration refused by the agent (see above)')
        }
        $repris = $reste
        Write-Host (M "ATTENTION : $inconnue, inconnu de cette version, n'est pas repris." "WARNING: $inconnue is unknown to this version and is not kept.")
    }
    Ecrire-SansBOM $Config $contenu # pas un renommage : le fichier garde ses droits
    Remove-Item -LiteralPath $essai -Force
    if ($repris.Count -gt 0) {
        Write-Host (M "Réglages posés à la main, repris : $(Noms-Reglages $repris)" "Settings made by hand, kept: $(Noms-Reglages $repris)")
    }

    $relancer = $false
    Start-Service -Name $NomService
    (Get-Service -Name $NomService).WaitForStatus('Running', [TimeSpan]::FromSeconds(30))
    Write-Host ''
    Write-Host (M "mirador-agent installé et démarré (machine $Nom)." "mirador-agent installed and started (machine $Nom).")
    if ($Jeton -and -not $tokenPresent) {
        Write-Host (M 'Approuver la machine dans l''interface (Machines) : l''agent attend l''approbation.' 'Approve the machine in the web interface (Machines): the agent is waiting for approval.')
    }
    Write-Host (M "Journal de l'agent : $(Join-Path $DossierEtat 'agent.log')" "Agent log: $(Join-Path $DossierEtat 'agent.log')")
} finally {
    if ($relancer -and (Test-Path -LiteralPath $Config)) {
        Start-Service -Name $NomService -ErrorAction SilentlyContinue
        Write-Host (M 'L''agent repart avec sa configuration d''avant.' 'The agent starts again with its previous configuration.')
    }
    Remove-Item -LiteralPath $temp -Recurse -Force -ErrorAction SilentlyContinue
}

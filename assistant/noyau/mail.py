"""Mails écrits par l'outil (lot N19) : règles PURES (ni base, ni réseau, ni disque, ni horloge).

Trois opérations : `transferer` (un mail reçu, avec un texte d'introduction), `repondre` (réponse par mail, objet
modifiable) et `creer` (un nouveau mail). Règle du titulaire : sur proposition validée par
le titulaire (ou sa parole vérifiée) l'outil écrit à qui il faut ; SEUL le mode automatique garde ses limites (aucun mandat
n'ouvre l'envoi automatique d'un mail). Prudence extrême sur les destinataires :

- seuls les destinataires `to` / `cc` / `bcc` DÉCLARÉS au pre-flight reçoivent le mail ; jamais ceux du mail d'origine ;
  la copie cachée n'est jamais héritée : elle est vide sauf `--bcc` explicite, et toujours posée explicitement ;
- le brouillon créé chez Graph est RELU avant l'envoi et comparé à la déclaration (`comparer_destinataires`,
  `comparer_pieces`) : tout écart = aucun envoi ;
- une liste noire configurable (`[mail] jamais_ecrire`) est un refus dur.
"""
import hashlib
import html as _html
import ntpath
import os
import posixpath
import re

from .. import i18n, plateforme
from .preflight import normaliser_texte
from .regles import SOURCE_DECLAREE, parole_acceptee

OPERATIONS = ("transferer", "repondre", "creer")
TYPES_JOURNAL = {"transferer": "mail-transfert", "repondre": "mail-reponse", "creer": "mail-nouveau"}

PIECE_DIRECTE_MAX = 3 * 1024 * 1024  # au plus : fileAttachment en un seul POST ; au-delà, session d'envoi
PIECE_MAX = 150 * 1024 * 1024        # octets par pièce : la limite de Microsoft Graph pour une session d'envoi ; au-delà : « à joindre à la main »
PIECES_TOTAL_MAX = 150 * 1024 * 1024  # octets au total pour les pièces ajoutées par l'outil
PIECES_TOTAL_AVERTIR = 20 * 1024 * 1024  # au-delà : avertissement au pre-flight (pas un refus)
MORCEAU = 12 * 327680                # 3 932 160 octets : multiple de 320 Kio exigé par Graph, sous les 4 Mo conseillés
EXTENSIONS_INTERDITES_DEFAUT = ("exe", "bat", "cmd", "com", "scr", "msi", "ps1", "vbs", "jar", "dll", "lnk", "apk")
# dossiers (relatifs à $HOME) dont aucun fichier ne se joint : secrets, jetons, base et sauvegardes
DOSSIERS_INTERDITS = (".config", ".ssh", ".gnupg", ".local/state/m365", ".local/state/assistant")
# , Windows : %APPDATA% entier (comme ~/.config : configuration M365, jeton, assistant.ini, et les secrets des
# autres logiciels), l'état sous %LOCALAPPDATA% (base, sauvegardes, pièces, ecritures.log), .ssh, .gnupg, .config
DOSSIERS_INTERDITS_WINDOWS = ("AppData/Roaming", "AppData/Local/assistant", "AppData/Local/m365", ".config", ".ssh", ".gnupg")
# dossiers interdits aussi comme préfixe de nom (`m365*` : m365, m365-watch…, comme ~/.local/state/m365*/ dans AGENTS.md)
_PREFIXES_INTERDITS = (".local/state/m365", "AppData/Local/m365")
_NOM_SUSPECT = re.compile(r"(?i)(token|\.env\b|^\.env|id_rsa|id_ed25519|credential|\.key$|\.pem$|\.p12$|\.pfx$)")
_ADRESSE = re.compile(r"^[^@\s<>,;\"']+@[^@\s<>,;\"']+\.[^@\s<>,;\"']+$")


# ====================================================================== adresses et destinataires

def normaliser_adresse(adresse):
    """Adresse en minuscules sans espaces ; None si ce n'est pas une adresse plausible."""
    a = (adresse or "").strip().lower()
    return a if _ADRESSE.match(a) else None


def _liste(adresses):
    """Adresses normalisées, sans doublon, ordre conservé. Une adresse illisible lève ValueError."""
    sortie = []
    for brute in adresses or []:
        a = normaliser_adresse(brute)
        if a is None:
            raise ValueError(i18n.t("msg.mail.unreadable_address", adresse=repr(brute)))
        if a not in sortie:
            sortie.append(a)
    return sortie


def calculer_destinataires(operation, original, to, cc, moi, bcc=()):
    """Destinataires EXACTS d'un mail -> {"to","cc","bcc","erreurs":[…],"retires":[…]}.

    original : le mail d'origine ({"auteur_mail","de_titulaire"}) ou None ; moi : adresse(s) du titulaire ; bcc : la copie
    cachée DÉCLARÉE (`--bcc`), vide par défaut.
    - jamais les autres destinataires du mail d'origine ; la copie cachée n'est jamais héritée, seulement déclarée ;
    - `repondre` sans `to` : l'expéditeur d'origine (sauf s'il est le titulaire : `--to` obligatoire) ;
    - `transferer` et `creer` : `to` obligatoire ;
    - l'adresse du titulaire n'est jamais ajoutée en copie (retirée de `cc`, signalée dans `retires`) ;
    - une adresse en `to` et en `cc` n'est gardée qu'en `to` ;
    - en copie cachée, l'adresse du titulaire et une adresse déjà en `to` ou `cc` sont retirées (signalées dans `retires`) :
      une même adresse n'est jamais à la fois visible et cachée."""
    erreurs, retires = [], []
    if operation not in OPERATIONS:
        return {"to": [], "cc": [], "bcc": [], "erreurs": [i18n.t("msg.mail.unknown_operation", operation=repr(operation))], "retires": []}
    mes = {m.strip().lower() for m in ([moi] if isinstance(moi, str) else (moi or [])) if m}
    try:
        a_to, a_cc, a_bcc = _liste(to), _liste(cc), _liste(bcc)
    except ValueError as e:
        return {"to": [], "cc": [], "bcc": [], "erreurs": [str(e)], "retires": []}
    if operation == "repondre" and not a_to:
        origine = normaliser_adresse((original or {}).get("auteur_mail"))
        if not origine or (original or {}).get("de_titulaire") or origine in mes:
            erreurs.append(i18n.t("msg.mail.reply_without_to"))
        else:
            a_to = [origine]
    if not a_to and not erreurs:
        erreurs.append(i18n.t("msg.mail.to_required"))
    for a in list(a_cc):
        if a in mes:
            a_cc.remove(a)
            retires.append(i18n.t("msg.mail.owner_removed_from_cc", adresse=a))
        elif a in a_to:
            a_cc.remove(a)
            retires.append(i18n.t("msg.mail.already_in_to", adresse=a))
    for a in list(a_bcc):
        if a in mes:
            a_bcc.remove(a)
            retires.append(i18n.t("msg.mail.owner_removed_from_bcc", adresse=a))
        elif a in a_to or a in a_cc:
            a_bcc.remove(a)
            retires.append(i18n.t("msg.mail.already_visible", adresse=a))
    return {"to": a_to, "cc": a_cc, "bcc": a_bcc, "erreurs": erreurs, "retires": retires}


def domaine(adresse):
    a = normaliser_adresse(adresse)
    return a.rsplit("@", 1)[1] if a else None


def alertes_domaine(destinataires, domaine_titulaire):
    """Destinataires HORS du domaine du titulaire -> [{"adresse","role"}] (AVERTISSEMENT au pre-flight, jamais un blocage).
    `domaine_titulaire` inconnu (None) : tous sont signalés."""
    d = (domaine_titulaire or "").strip().lower().lstrip("@")
    sortie = []
    for role in ("to", "cc", "bcc"):
        for a in destinataires.get(role) or []:
            if not d or domaine(a) != d:
                sortie.append({"adresse": a, "role": role})
    return sortie


def liste_noire(destinataires, motifs):
    """Destinataires présents dans la liste noire `[mail] jamais_ecrire` -> [{"adresse","motif"}]. Un motif est une
    adresse exacte ou un domaine (`@fournisseur.example`, `fournisseur.example` : ce domaine et ses sous-domaines)."""
    motifs = [m.strip().lower() for m in motifs if m and m.strip()]
    trouves = []
    for role in ("to", "cc", "bcc"):
        for a in destinataires.get(role) or []:
            for m in motifs:
                if "@" in m.lstrip("@"):
                    ok = a == m
                else:
                    dom = m.lstrip("@")
                    d = domaine(a) or ""
                    ok = d == dom or d.endswith("." + dom)
                if ok:
                    trouves.append({"adresse": a, "motif": m})
                    break
    return trouves


def lire_liste_noire(texte):
    """Valeur de `[mail] jamais_ecrire` (séparateurs virgule, point-virgule, espaces) -> liste de motifs."""
    return [m for m in re.split(r"[,;\s]+", (texte or "").strip().lower()) if m]


def refus_liste_noire(trouves):
    return [{"code": "destinataire_interdit", "regle": i18n.t("msg.mail.rule_blocklist"),
             "raison": i18n.t("msg.mail.blocklisted", adresse=t["adresse"], motif=t["motif"])} for t in trouves]


def comparer_destinataires(attendus, reels):
    """Compare la liste déclarée et le brouillon relu, rôle par rôle (adresses normalisées, casse et doublons ignorés).
    -> {"ok": bool, "ecarts": {role: {"en_trop":[…], "manquants":[…]}}}. Une adresse en copie cachée non déclarée est « en trop »
    dans `bcc`. Une adresse illisible dans le brouillon est comparée telle quelle (minuscules) : elle est « en trop »."""
    def ens(liste):
        return {(normaliser_adresse(a) or str(a).strip().lower()) for a in liste or []}
    ecarts = {}
    for role in ("to", "cc", "bcc"):
        a, r = ens((attendus or {}).get(role)), ens((reels or {}).get(role))
        if a != r:
            ecarts[role] = {"en_trop": sorted(r - a), "manquants": sorted(a - r)}
    return {"ok": not ecarts, "ecarts": ecarts}


def libelle_ecart(attendus, reels):
    """Les deux listes, lisibles (pour le refus `destinataires_ecart`)."""
    def f(d):
        return "to=%s cc=%s bcc=%s" % tuple(",".join(sorted((d or {}).get(r) or [])) or "-" for r in ("to", "cc", "bcc"))
    return i18n.t("msg.mail.declared_vs_draft", declares=f(attendus), brouillon=f(reels))


# ====================================================================== pièces jointes

def nom_suspect(nom):
    return bool(_NOM_SUSPECT.search(nom or ""))


def dossiers_interdits(systeme=None):
    return DOSSIERS_INTERDITS_WINDOWS if plateforme.systeme(systeme) == plateforme.WINDOWS else DOSSIERS_INTERDITS


def sous_dossier_interdit(chemin_absolu, home, systeme=None):
    """Le dossier interdit (relatif à `home`) qui contient `chemin_absolu`, ou None (pur, sur les chaînes).

    `systeme` (défaut : le système réel ; simulable) : Linux compare à la casse près (comme avant) ; macOS (APFS) et Windows
    sans la casse, Windows avec ses séparateurs."""
    s = plateforme.systeme(systeme)
    chemins = ntpath if s == plateforme.WINDOWS else posixpath
    if s == plateforme.LINUX:
        def norm(x):
            return chemins.normpath(x)
    else:
        def norm(x):
            return chemins.normcase(chemins.normpath(x)).lower()
    c = norm(chemin_absolu)
    for d in dossiers_interdits(s):
        base = norm(chemins.join(home, d))
        if c == base or c.startswith(base + chemins.sep) or (d in _PREFIXES_INTERDITS and c.startswith(base)):
            return d
    return None


def extension(nom):
    return os.path.splitext(nom or "")[1].lstrip(".").lower()


def lire_extensions(texte):
    """Valeur de `[mail] extensions_interdites` -> liste (vide ou absente : le défaut codé)."""
    liste = [e.lstrip(".*") for e in re.split(r"[,;\s]+", (texte or "").strip().lower()) if e.strip(".*")]
    return liste or list(EXTENSIONS_INTERDITES_DEFAUT)


def controler_piece(info, home, extensions_interdites, systeme=None):
    """Refus (liste de dicts `piece_interdite`) d'UNE pièce locale. info : {"chemin" (donné), "reel" (chemin résolu),
    "nom", "taille", "existe", "est_fichier", "est_lien"}."""
    def refus(raison):
        return {"code": "piece_interdite", "regle": i18n.t("msg.mail.rule_attachments"),
                "raison": "%s : %s" % (info.get("chemin"), raison)}
    r = []
    if not info.get("existe"):
        return [refus(i18n.t("msg.mail.file_not_found"))]
    if info.get("est_lien"):
        r.append(refus(i18n.t("msg.mail.symlink_refused")))
    if not info.get("est_fichier"):
        r.append(refus(i18n.t("msg.mail.not_regular_file")))
    for chemin in {info.get("chemin"), info.get("reel")} - {None}:
        d = sous_dossier_interdit(chemin, home, systeme)
        if d:
            r.append(refus(i18n.t("msg.mail.forbidden_folder", dossier=d)))
            break
    if nom_suspect(info.get("nom")):
        r.append(refus(i18n.t("msg.mail.secret_like_name")))
    if extension(info.get("nom")) in set(extensions_interdites):
        r.append(refus(i18n.t("msg.mail.forbidden_extension", extension=extension(info.get("nom")))))
    if (info.get("taille") or 0) > PIECE_MAX:
        r.append(refus(i18n.t("msg.mail.file_too_big", taille=info["taille"] // (1024 * 1024),
                              max=PIECE_MAX // (1024 * 1024))))
    if (info.get("taille") or 0) == 0:
        r.append(refus(i18n.t("msg.mail.empty_file")))
    return r


def controler_total_pieces(tailles):
    if sum(tailles) > PIECES_TOTAL_MAX:
        return [{"code": "piece_interdite", "regle": i18n.t("msg.mail.rule_attachments"),
                 "raison": i18n.t("msg.mail.total_too_big", taille=sum(tailles) // (1024 * 1024),
                                  max=PIECES_TOTAL_MAX // (1024 * 1024))}]
    return []


def par_session(taille):
    """Une pièce de cette taille se joint-elle par session d'envoi (et non en un seul POST) ? (pur)"""
    return taille > PIECE_DIRECTE_MAX


def morceaux(taille, morceau=MORCEAU):
    """Découpage d'une pièce en plages d'octets [(debut, fin)] INCLUSIVES, pour les `Content-Range` d'une session (pur)."""
    if taille <= 0:
        return []
    return [(d, min(d + morceau, taille) - 1) for d in range(0, taille, morceau)]


def avertissement_total(tailles):
    """Avertissement (texte) quand le total des pièces dépasse `PIECES_TOTAL_AVERTIR`, sinon None (pur)."""
    total = sum(tailles)
    if total <= PIECES_TOTAL_AVERTIR:
        return None
    return i18n.t("msg.mail.total_warning", total=total // (1024 * 1024), seuil=PIECES_TOTAL_AVERTIR // (1024 * 1024))


def sha256_octets(octets):
    return hashlib.sha256(octets).hexdigest()


def signature_pieces(pieces):
    """Empreinte stable des pièces locales : [(nom, taille, sha256)] triés."""
    return sorted((p["nom"], int(p["taille"]), p["sha256"]) for p in pieces or [])


def comparer_pieces_fichiers(declarees, actuelles):
    """Pièces confirmées contre pièces lues au moment de l'envoi -> liste d'écarts lisibles (vide = identiques). Même
    nom et même taille mais contenu différent (sha256) = écart."""
    a, b = signature_pieces(declarees), signature_pieces(actuelles)
    if a == b:
        return []
    noms_a, noms_b = {x[0] for x in a}, {x[0] for x in b}
    ecarts = [i18n.t("msg.mail.attachment_added", nom=n) for n in sorted(noms_b - noms_a)] + \
             [i18n.t("msg.mail.attachment_removed", nom=n) for n in sorted(noms_a - noms_b)]
    for x in a:
        for y in b:
            if x[0] == y[0] and x != y:
                ecarts.append(i18n.t("msg.mail.attachment_modified", nom=x[0]))
    return ecarts or [i18n.t("msg.mail.attachments_list_differs")]


def tailles_compatibles(attendue, reelle):
    """Graph rend la taille d'une pièce avec un léger surcoût (en-têtes, encodage) : tolérance de 10 % + 2 Ko."""
    return abs((reelle or 0) - (attendue or 0)) <= 2048 + 0.10 * (attendue or 0)


def comparer_pieces(attendues, reelles):
    """Pièces du brouillon relu contre les pièces annoncées. attendues / reelles : [{"nom","taille"}] (hors images
    « inline » des signatures). -> {"ok": bool, "ecarts": [str]}. Noms comparés comme multiensemble (un doublon compte),
    tailles à la tolérance de `tailles_compatibles`."""
    restantes = list(reelles or [])
    ecarts = []
    for a in attendues or []:
        trouve = next((r for r in restantes if r.get("nom") == a.get("nom")), None)
        if trouve is None:
            ecarts.append(i18n.t("msg.mail.attachment_missing_in_draft", nom=a.get("nom")))
            continue
        restantes.remove(trouve)
        if not tailles_compatibles(a.get("taille"), trouve.get("taille")):
            ecarts.append(i18n.t("msg.mail.size_differs", nom=a.get("nom"), annoncee=a.get("taille"),
                                 brouillon=trouve.get("taille")))
    for r in restantes:
        ecarts.append(i18n.t("msg.mail.extra_attachment_in_draft", nom=r.get("nom")))
    return {"ok": not ecarts, "ecarts": ecarts}


# ====================================================================== images dans le corps (visum#77)
# Un repère `[image: nom]` dans le texte, une option `--inline nom=chemin` par image. Le corps part en HTML, l'image
# référencée par `cid:`. Seuls PNG, JPEG et GIF, reconnus à leurs premiers octets, au plus `IMAGE_MAX` chacune.
# L'empreinte de chaque image entre dans le contenu scellé (`hash_mail`) : une image ne peut pas changer après validation.

IMAGE_MAX = PIECE_DIRECTE_MAX           # octets par image : jointe en un seul POST chez Graph, jamais par session
IMAGES_TYPES = (("image/png", b"\x89PNG\r\n\x1a\n"), ("image/jpeg", b"\xff\xd8\xff"),
                ("image/gif", b"GIF87a"), ("image/gif", b"GIF89a"))
_RE_REPERE = re.compile(r"\[image:[ \t]*([^\]\n]+?)[ \t]*\]", re.I)


def _refus_image(raison):
    return {"code": "image_refusee", "regle": i18n.t("msg.mail.rule_inline_images"), "raison": raison}


def reperes(texte):
    """Les noms des repères `[image: nom]` du texte, dans l'ordre, sans doublon (pur)."""
    vus = []
    for n in _RE_REPERE.findall(texte or ""):
        if n not in vus:
            vus.append(n)
    return vus


def lire_inline(valeurs):
    """Les `--inline nom=chemin` -> ([(nom, chemin)], refus). Un nom en double, ou sans `=`, est refusé (pur)."""
    paires, refus = [], []
    for v in valeurs or ():
        nom, sep, chemin = str(v).partition("=")
        nom, chemin = nom.strip(), chemin.strip()
        if not sep or not nom or not chemin or "]" in nom:
            refus.append(_refus_image(i18n.t("msg.mail.inline_syntax", valeur=v)))
        elif nom in [n for n, _ in paires]:
            refus.append(_refus_image(i18n.t("msg.mail.inline_duplicate", nom=nom)))
        else:
            paires.append((nom, chemin))
    return paires, refus


def controler_reperes(texte, noms):
    """Refus quand un repère n'a pas son `--inline`, ou un `--inline` n'a pas de repère (pur ; avant tout appel)."""
    dans_texte, declares = reperes(texte), list(noms or ())
    return [_refus_image(i18n.t("msg.mail.placeholder_without_inline", nom=n)) for n in dans_texte if n not in declares] + \
        [_refus_image(i18n.t("msg.mail.inline_without_placeholder", nom=n)) for n in declares if n not in dans_texte]


def type_image(octets):
    """Le type MIME d'une image PNG, JPEG ou GIF reconnue à ses premiers octets, sinon None (pur)."""
    for mime, magie in IMAGES_TYPES:
        if (octets or b"").startswith(magie):
            return mime
    return None


def controler_image(nom, octets):
    """Refus d'UNE image en ligne : type (premiers octets) et taille (pur)."""
    if type_image(octets) is None:
        return [_refus_image(i18n.t("msg.mail.inline_not_image", nom=nom))]
    if len(octets) > IMAGE_MAX:
        return [_refus_image(i18n.t("msg.mail.inline_too_big", nom=nom, taille=len(octets), max=IMAGE_MAX))]
    return []


def cid_image(nom, sha256):
    """Content-ID stable d'une image : tiré de son empreinte et de son nom, le même au pre-flight et à l'envoi (pur)."""
    return "img-%s@inline" % hashlib.sha256(("%s|%s" % (nom, sha256)).encode("utf-8")).hexdigest()[:16]


def pieces_a_lister(a_pieces, connues):
    """The mail has attachments and none is known (pure): the history backfill notes them without listing them."""
    return bool(a_pieces) and not connues


def est_en_ligne(piece):
    return bool((piece or {}).get("cid"))


def _source_cid(image):
    return "cid:%s" % image["cid"]


def html_avec_images(html, images, source=_source_cid):
    """Le HTML du corps, chaque repère remplacé par `<img src="…">` (pur). `images` : [{"nom", …}] ; `source(image)` donne
    l'adresse de l'image (`cid:…` pour un mail, `../hostedContents/N/$value` pour un message Teams, visum#113). Le HTML vient
    de `markdown_vers_html` ou `texte_vers_html` (échappé) : le repère y est cherché sous sa forme échappée."""
    par_nom = {_html.escape(i["nom"], quote=True): i for i in images or ()}      # comme `texte._inline`

    def remplacer(m):
        i = par_nom.get(m.group(1))
        if i is None:
            return m.group(0)
        return '<img src="%s" alt="%s">' % (_html.escape(source(i)), _html.escape(i["nom"]))
    return _RE_REPERE.sub(remplacer, html or "")


def verifier_images_scellees(scellees, envoyees):
    """Refus (liste) quand les images en ligne de l'envoi ne sont pas celles scellées à la confirmation (pur ; visum#113,
    message Teams). Même règle que les pièces d'un mail : nom, taille et sha256 de chaque image. Les pièces jointes (sans
    `cid`) sont ignorées des deux côtés."""
    ecarts = comparer_pieces_fichiers([p for p in scellees or [] if est_en_ligne(p)],
                                      [p for p in envoyees or [] if est_en_ligne(p)])
    if not ecarts:
        return []
    return [{"code": "preflight_pieces_differentes", "regle": "pre-flight",
             "raison": i18n.t("mail.images_differentes", ecarts=i18n.sep_liste().join(ecarts))}]


def comparer_images(attendues, reelles):
    """Images en ligne annoncées contre celles du brouillon relu (pur). attendues : [{"nom","cid","taille"}] ; reelles :
    [{"cid","taille"}] (les autres images en ligne du brouillon, une signature par exemple, sont ignorées)."""
    par_cid = {(r.get("cid") or "").strip("<>"): r for r in reelles or ()}
    ecarts = []
    for a in attendues or ():
        r = par_cid.get(a["cid"])
        if r is None:
            ecarts.append(i18n.t("msg.mail.inline_missing_in_draft", nom=a["nom"]))
        elif not tailles_compatibles(a.get("taille"), r.get("taille")):
            ecarts.append(i18n.t("msg.mail.size_differs", nom=a["nom"], annoncee=a.get("taille"), brouillon=r.get("taille")))
    return {"ok": not ecarts, "ecarts": ecarts}


# ====================================================================== liaison à la confirmation

def hash_mail(objet, destinataires, pieces):
    """Empreinte liée à la confirmation : objet + to/cc/bcc + pièces (nom, taille, sha256) + images en ligne
    (nom, taille, sha256, cid ; visum#77). Sans image, l'empreinte est celle d'avant ; sans copie cachée, la ligne `bcc=`
    reste vide : l'empreinte est celle d'avant `--bcc`."""
    jointes = [p for p in pieces or [] if not est_en_ligne(p)]
    images = sorted((p["nom"], int(p["taille"]), p["sha256"], p["cid"]) for p in pieces or [] if est_en_ligne(p))
    brut = "\n".join(["objet=" + (objet or ""),
                      "to=" + ",".join(sorted(destinataires.get("to") or [])),
                      "cc=" + ",".join(sorted(destinataires.get("cc") or [])),
                      "bcc=" + ",".join(sorted(destinataires.get("bcc") or []))] +
                     ["piece=%s|%d|%s" % t for t in signature_pieces(jointes)] +
                     ["image=%s|%d|%s|%s" % t for t in images])
    return hashlib.sha256(brut.encode("utf-8")).hexdigest()


def verifier_liaison(preflight, operation, objet, destinataires, pieces):
    """Refus (liste) quand l'objet, les listes to/cc/bcc ou les pièces de l'envoi ne sont pas ceux de la confirmation (une
    copie cachée ajoutée, retirée ou changée après la confirmation est refusée).
    preflight : ligne décodée avec `mail_operation`, `destinataires_mail` ({to,cc,bcc}), `objet_confirme`,
    `pieces_jointes` (liste), `mail_sha256`."""
    refus = []
    if not preflight or not preflight.get("mail_operation"):
        return [{"code": "preflight_pas_mail", "regle": "pre-flight",
                 "raison": i18n.t("mail.preflight_non_mail")}]
    if preflight["mail_operation"] != operation:
        refus.append({"code": "preflight_action_differente", "regle": "pre-flight",
                      "raison": i18n.t("mail.operation_differente", attendu=preflight["mail_operation"], recu=operation)})
    decl = preflight.get("destinataires_mail") or {}
    cmp_ = comparer_destinataires(decl, destinataires)
    if not cmp_["ok"]:
        refus.append({"code": "preflight_destinataires_differents", "regle": "pre-flight",
                      "raison": i18n.t("mail.destinataires_differents", ecart=libelle_ecart(decl, destinataires))})
    if (preflight.get("objet_confirme") or "") != (objet or ""):
        refus.append({"code": "preflight_objet_different", "regle": "pre-flight",
                      "raison": i18n.t("mail.objet_different")})
    ecarts = comparer_pieces_fichiers(preflight.get("pieces_jointes") or [], pieces or [])
    if ecarts:
        refus.append({"code": "preflight_pieces_differentes", "regle": "pre-flight",
                      "raison": i18n.t("mail.pieces_differentes", ecarts=i18n.sep_liste().join(ecarts))})
    if not refus and preflight.get("mail_sha256") != hash_mail(objet, destinataires, pieces):
        refus.append({"code": "preflight_mail_different", "regle": "pre-flight",
                      "raison": i18n.t("mail.empreinte_differente")})
    return refus


# ====================================================================== contrôle de l'envoi

def controler_mail(demande):
    """Liste de TOUS les refus applicables à un mail (transfert, réponse, création) ; vide = autorisé (pur).

    demande : {operation, mode:{envoi, regle_mode_id}, auto_suspendu, proposition, parole, parole_refusee, destinataires:{to,cc,bcc},
               liste_noire:[{adresse,motif}], pieces_non_lues, verification, copie_cachee_possible}
    - une copie cachée n'est permise que si le connecteur du compte sait la poser et la relire (`copie_cachee_possible`,
      faux par défaut : refus `copie_cachee`) ;
    - sur proposition validée par le titulaire OU parole acceptée (`regles.parole_acceptee` : vérifiée, ou déclarée quand
      `verification` vaut `none`), l'outil écrit à qui il faut (plus de limite « mail au titulaire seul ») ; la proposition
      seule ne suffit que décidée, sur une parole acceptée ;
    - mode `jamais` : seulement s'il vient d'une règle de la matrice (le défaut `mail -> jamais` du type de canal est écarté
      avant, par `regles.sans_defaut_mail`) ;
    - mode `auto` : jamais d'envoi automatique de mail (aucun mandat ne l'ouvre) ; un mail part sur validation du titulaire."""
    def refus(code, raison, regle):
        return {"code": code, "raison": raison, "regle": regle}
    r = []
    mode = demande.get("mode") or {}
    envoi = mode.get("envoi", "proposition")
    prop, parole = demande.get("proposition"), demande.get("parole")
    regle_mode = "regle_mode %s" % mode["regle_mode_id"] if mode.get("regle_mode_id") else i18n.t("regles.matrice_defaut")
    if envoi == "jamais":
        r.append(refus("mode_jamais", i18n.t("mail.mode_jamais"), regle_mode))
    parole_ok = parole_acceptee(parole, demande.get("verification"))
    prop_ok = bool(prop) and prop.get("etat") in ("decidee", "validee") and prop.get("reponse") not in ("refuse", "sans_suite") \
        and parole_ok
    if not prop_ok and not (parole_ok and not prop):
        if envoi == "auto":
            r.append(refus("mail_auto_interdit", i18n.t("mail.auto_interdit"), "mail"))
            if demande.get("auto_suspendu"):
                r.append(refus("auto_suspendu", i18n.t("regles.auto_suspendu"), "reglage auto_suspendu"))
        if not prop and not parole and not demande.get("parole_refusee"):   # refused approval: its refusal says why
            r.append(refus("proposition_absente", i18n.t("mail.proposition_absente"), regle_mode))
        elif prop and not prop_ok:
            detail = i18n.t("regles.proposition_deja_envoyee") if prop.get("etat") == "envoyee" else i18n.t("regles.proposition_non_validee_detail")
            r.append(refus("proposition_non_validee", i18n.t("regles.proposition_non_validee", detail=detail), "proposition"))
        if parole and not parole_ok:
            r.append(refus("parole_non_verifiee", i18n.t("mail.parole_non_verifiee"), "parole"))
        elif prop and not parole:
            r.append(refus("parole_non_verifiee", i18n.t("mail.parole_validation_non_verifiee"), "parole"))
    if prop and prop.get("etat") == "envoyee":
        r.append(refus("proposition_non_validee", i18n.t("mail.proposition_deja_envoyee"), "proposition"))
    r += refus_liste_noire(demande.get("liste_noire") or [])
    d = demande.get("destinataires") or {}
    if not (d.get("to") or []):
        r.append(refus("destinataire_absent", i18n.t("mail.destinataire_absent"), "pre-flight"))
    if (d.get("bcc") or []) and not demande.get("copie_cachee_possible"):
        r.append(refus("copie_cachee", i18n.t("mail.copie_cachee"), "destinataires"))
    if demande.get("operation") == "transferer" and (demande.get("pieces_non_lues") or 0) > 0:
        r.append(refus("pieces_non_lues", i18n.t("mail.pieces_non_lues", n=demande["pieces_non_lues"]), "piece.lue_le"))
    # dédoublonnage (même code, même raison)
    vus, sortie = set(), []
    for x in r:
        cle = (x["code"], x["raison"])
        if cle not in vus:
            vus.add(cle)
            sortie.append(x)
    return sortie


def a_l_expediteur_seul(message, destinataires, moi):
    """True when the reply goes to the sender of the original mail and nobody else: what a proposal shows (pure)."""
    attendus = calculer_destinataires("repondre", {"auteur_mail": message.get("auteur_mail"),
                                                   "de_titulaire": bool(message.get("de_titulaire"))}, [], [], moi)
    return not attendus["erreurs"] and comparer_destinataires(attendus, destinataires)["ok"]


def verifier_proposition(proposition, canal_type, operation, message, texte, texte_valide, objet, destinataires, pieces,
                         moi, accord=False):
    """Refus (liste) quand le mail à envoyer n'est pas celui de la proposition décidée (pur).

    Une proposition porte une RÉPONSE : le message d'origine, son expéditeur, un texte. Tout le reste (transfert, nouveau
    mail, autre destinataire, copie, autre objet, pièce ou image) n'y figure pas : il faut un accord pour ce mail-là.
    proposition : {id, message_id} ; canal_type : type de son canal ; message : le mail d'origine ou None ; texte_valide :
    le texte décidé par le titulaire ; accord : un accord accepté accompagne la proposition : sur une réponse, il autorise
    ce qu'elle ne montre pas (destinataires, copie, objet, pièces), jamais un autre texte ni un autre message."""
    if canal_type != "conversation_mail" or proposition.get("message_id") is None:
        return [{"code": "proposition_pas_mail", "regle": "proposition",
                 "raison": i18n.t("mail.proposition_pas_mail", id=proposition["id"])}]
    if message is not None and proposition["message_id"] != message["id"]:
        return [{"code": "proposition_autre_message", "regle": "proposition",
                 "raison": i18n.t("msg.services_mail.proposal_other_message", proposition=proposition["id"],
                                  message=proposition["message_id"], attendu=message["id"])}]
    ecarts = []
    autre_texte = normaliser_texte(texte) != normaliser_texte(texte_valide)
    if autre_texte:
        ecarts.append(i18n.t("mail.proposition_ecart_texte"))
    reponse = operation == "repondre" and message is not None
    accord = accord and reponse
    if not reponse:
        ecarts.append(i18n.t("mail.proposition_ecart_operation"))
    elif not accord:
        if not a_l_expediteur_seul(message, destinataires, moi):
            ecarts.append(i18n.t("mail.proposition_ecart_destinataires"))
        if objet != objet_final("repondre", None, message.get("objet")):
            ecarts.append(i18n.t("mail.proposition_ecart_objet"))
    if pieces and not accord:
        ecarts.append(i18n.t("mail.proposition_ecart_pieces"))
    if not ecarts:
        return []
    voie = "mail.proposition_voie_autre" if not reponse else \
        "mail.proposition_voie_texte" if autre_texte else "mail.proposition_voie_reponse"
    return [{"code": "proposition_mail_different", "regle": "proposition",
             "raison": i18n.t("mail.proposition_differente", id=proposition["id"],
                              ecarts=i18n.sep_liste().join(ecarts),
                              voie=i18n.m(voie, id=proposition["id"], message=message["id"] if message else None))}]


def refus_parole_mail(parole, fil_titulaire, deja_utilisee):
    """Refus (liste) de la parole (`--approval`) qui autorise un mail, seule ou avec une proposition : au canal de contrôle du titulaire ou dans son chat de notes,
    jamais déjà utilisée pour un autre mail (pur). Un accord déclaré n'a pas de fil : seul son usage unique se contrôle."""
    refus = []
    if (parole.get("source") or "bridge") not in ("notes", SOURCE_DECLAREE) \
            and str(parole.get("canal_fil")) != str(fil_titulaire):
        refus.append({"code": "parole_hors_fil", "regle": "parole",
                      "raison": i18n.t("mail.parole_hors_fil", fil=parole.get("canal_fil"), attendu=fil_titulaire)})
    if deja_utilisee:
        refus.append({"code": "parole_deja_utilisee", "regle": "parole",
                      "raison": i18n.t("mail.parole_deja_utilisee")})
    return refus


def cle_reservation(operation, message_id, destinataires, objet=None, texte_sha=None):
    """Clé de la réservation d'envoi : opération | message | empreinte des destinataires (to/cc) ; pour une création (aucun
    message), l'objet et l'empreinte du texte y entrent aussi (deux mails différents au même destinataire restent possibles).
    La copie cachée n'y entre pas, exprès : un envoi incertain bloque aussi le même mail avec une autre copie cachée (les
    destinataires visibles le recevraient deux fois), et la clé d'un mail sans copie cachée reste celle d'avant."""
    d = hashlib.sha256((",".join(sorted(destinataires.get("to") or [])) + "|" +
                        ",".join(sorted(destinataires.get("cc") or []))).encode()).hexdigest()[:24]
    cle = "%s|%s|%s" % (operation, message_id if message_id is not None else "-", d)
    if operation == "creer":
        cle += "|" + hashlib.sha256(((objet or "") + "|" + (texte_sha or "")).encode()).hexdigest()[:16]
    return cle


def objet_final(operation, objet_donne, objet_original):
    """Objet du mail : celui donné (`--objet`, y compris sur une réponse ou un transfert) ; sinon `Re: …` / `TR: …` ;
    `creer` exige un objet."""
    objet = (objet_donne or "").strip()
    if objet:
        return objet
    o = (objet_original or "").strip()
    if operation == "repondre":
        return o if re.match(r"(?i)^(re|réf|rép)\s*:", o) else "Re: %s" % o  # fr-data
    if operation == "transferer":
        return o if re.match(r"(?i)^(tr|fw|fwd)\s*:", o) else "TR: %s" % o
    return ""

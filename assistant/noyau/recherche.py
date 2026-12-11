"""Recherche sémantique (lot N15) : règles PURES (ni base, ni disque, ni réseau, ni modèle).

Constructeurs du texte indexé de chaque objet, troncature, hash, décision d'indexation (nouveau / modifié / inchangé),
découpage en lots et budget, vecteurs (octets float32, normalisation, produit scalaire = cosinus), fusion de classements
(reciprocal rank fusion). Indicatif seulement : ce module ne décide rien.
"""
import hashlib
import heapq
import html
import math
import re
import unicodedata
from array import array
from datetime import timedelta

from .. import i18n
from . import passages, temps

MAX_CHARS = 1500            # texte d'un document tronqué ici (le modèle coupe de toute façon à 512 jetons)
MIN_UTILE = 8               # moins de caractères alphanumériques : non indexé

# Modèles connus : préfixes de tâche (le modèle e5 en exige ; MiniLM aucun), fichier ONNX, dimension.
MODELES = {
    "multilingual-e5-small": {"depot": "Xenova/multilingual-e5-small", "dim": 384, "prefixe_requete": "query: ",
                              "prefixe_document": "passage: "},
    "paraphrase-multilingual-MiniLM-L12-v2": {"depot": "Xenova/paraphrase-multilingual-MiniLM-L12-v2", "dim": 384,
                                              "prefixe_requete": "", "prefixe_document": ""},
}
MODELE_DEFAUT = "multilingual-e5-small"
TYPES = ("message", "personne", "sujet", "dossier", "rule", "note", "evenement", "journal", "proposition")
TYPES_REQUETE = TYPES
VERBE_LIEN = {"message": "message show %d", "personne": "person show %d", "sujet": "topic show %d",
              "dossier": "case show %d", "rule": "rule show %d",
              "note": "note list --on %s", "evenement": "agenda list", "journal": "log list",
              "proposition": "proposal show %d"}


# ---------------------------------------------------------------- texte
def prefixe(modele, genre):
    """Préfixe de tâche du modèle : genre 'document' (indexation) ou 'requete'."""
    if genre not in ("document", "requete"):
        raise ValueError(i18n.t("msg.recherche.unknown_kind", kind=repr(genre)))
    return MODELES.get(modele, {}).get("prefixe_" + genre, "")


def nettoyer(texte):
    return re.sub(r"\s+", " ", texte or "").strip()


_INVISIBLES = re.compile("[\u00ad\u034f\u061c\u115f\u1160\u17b4\u17b5\u180e\u200b-\u200f\u202a-\u202e\u2060-\u2064\ufeff]")


def lisible(texte):
    """A text to be shown: its HTML entities read, without the invisible characters mails are padded with (pur)."""
    if not texte:
        return texte
    return _INVISIBLES.sub("", html.unescape(texte) if "&" in texte else texte)


def tronquer(texte, n=MAX_CHARS):
    t = nettoyer(texte)
    return t if len(t) <= n else t[:n].rstrip()


def caracteres_utiles(texte):
    return sum(map(str.isalnum, texte or ""))


def hash_texte(texte):
    return hashlib.sha256((texte or "").encode("utf-8")).hexdigest()


def _g(d, cle):
    """Valeur d'une clé d'un dict ou d'une ligne SQLite (None si absente)."""
    try:
        return d[cle]
    except (KeyError, IndexError):
        return None


def document(table, objet_id, morceaux, n=MAX_CHARS, titre=None, corps=None):
    """Document à indexer {table, id, texte, hash, titre, corps, source} ; None si le texte utile est trop court. `texte` :
    the head, which has its own vector; `corps`: the whole text, cut into passages that have theirs (`passages_de`);
    `source`: what changes when the passages are to be made again."""
    texte = tronquer(" ".join(nettoyer(m) for m in morceaux if m and nettoyer(m)), n)
    if caracteres_utiles(texte) < MIN_UTILE:
        return None
    titre = nettoyer(titre)
    return {"table": table, "id": objet_id, "texte": texte, "hash": hash_texte(texte), "titre": titre, "corps": corps or "",
            "source": hash_texte("%d\n%s\n%s" % (passages.VERSION, titre, corps or ""))}


def passages_de(doc):
    """The passages of a document that deserve a vector of their own, in order; none when the head says it all (pur)."""
    if not doc["corps"]:
        return []
    xs = passages.decouper(doc["corps"])
    if len(xs) < 2 and len(nettoyer(doc["corps"])) <= MAX_CHARS:
        return []
    return [x for x in xs if caracteres_utiles(x) >= MIN_UTILE]


def texte_passage(doc, passage):
    """What the model reads of a passage: its title in front (pur)."""
    return "%s. %s" % (doc["titre"], passage) if doc["titre"] else passage


def texte_entier(doc):
    return " ".join(x for x in (doc["titre"], doc["corps"]) if x) or doc["texte"]


_BANDEAU = re.compile(r"\b(\w{6,})BannerStart\b.*?\b\1BannerEnd\b", re.DOTALL)


def sans_bandeau(texte):
    """A text without the security banner a mail filter puts in the mails from outside: what stands between its own two
    marks, and nothing else (pur)."""
    return _BANDEAU.sub("", texte) if texte and "BannerStart" in texte else texte


def doc_message(m, n=MAX_CHARS):
    """m : objet, corps_texte. L'émetteur n'entre pas dans le texte (il vit dans les métadonnées du résultat)."""
    corps = sans_bandeau(_g(m, "corps_texte") or "")
    return document("message", m["id"], [_g(m, "objet"), corps[:3 * n]], n, _g(m, "objet"), corps)


GLOSE_RELATION = {"parent_de": ("parent (père, mère, famille) de", "enfant (famille) de"),  # fr-data
                  "manager_de": ("manager de", "managé par")}  # fr-data


def texte_relation(type_, autre_nom, sortante):
    """Relation en langage naturel (sortante : la personne est le sujet du type)."""
    g = GLOSE_RELATION.get(type_)
    lib = g[0 if sortante else 1] if g else type_.replace("_", " ")
    return "%s %s" % (lib, autre_nom)


MAX_CHARS_PERSONNE = 2000      # document « personne » : plus riche qu'un message (le modèle coupe à 512 jetons)
IDENTITE = ("fonction", "organisation", "entite", "lien_titulaire")      # faits qui entrent dans l'identité, pas dans « faits »
ORDRE_FAITS = ("relation", "resume", "contexte", "role", "consigne", "regles_assistant", "ton", "style_ton", "style_tutoiement")
# plafond de chaque section (caractères) : une section bavarde ne chasse pas les suivantes ; la fin du texte est coupée à n.
CAP_SECTION = {"identite": 420, "faits": 820, "sujets": 300, "notes": 300, "relations": 260, "groupes": 100, "dossiers": 200}
CAP_ITEM = 300


def _cap(texte, n):
    t = nettoyer(texte)
    return t if len(t) <= n else t[:n].rstrip()


def _liste(libelle, items, cap):
    items = [nettoyer(i) for i in items if i and nettoyer(i)]
    return _cap("%s : %s." % (libelle, " ; ".join(_cap(i, CAP_ITEM) for i in items)), cap) if items else None


def texte_sujet_personne(s):
    """Sujet d'une personne en langage naturel : chaîne telle quelle, ou (libellé, slug, rôle) / dict -> « libellé [slug], rôle »."""
    if isinstance(s, str):
        return s
    if isinstance(s, dict):
        lib, slug, role = s.get("libelle"), s.get("slug"), s.get("role")
    else:
        lib, slug, role = (list(s) + [None, None, None])[:3]
    return "%s%s%s" % (lib or slug or "", " [%s]" % slug if slug and lib else "", ", rôle %s" % role if role else "")  # fr-data


def doc_personne(p, n=MAX_CHARS_PERSONNE):
    """UN document par personne, dans l'ordre : identité (nom, alias, lien avec le titulaire, fonction, organisation, entité), TOUS les
    faits en cours (valeur comprise, ceux qui disent qui elle est et comment lui parler d'abord), ses sujets avec leur rôle, ses
    notes en cours, ses relations (avec le nom de l'autre), ses groupes, ses dossiers ouverts, la confiance. Chaque section est
    plafonnée, l'ensemble borné à n : les éléments les moins importants sont en dernier. Toute modification change le texte, donc
    le hash. p : id, nom, nature, alias [str], fonction, organisation, faits [(attribut, valeur)], sujets [str | (libellé, slug,
    rôle)], notes [str], relations [str], groupes [str], dossiers [str], confiance (niveau ou None)."""
    faits = [(a, v) for a, v in (_g(p, "faits") or []) if v and nettoyer(v)]
    premier = {}
    for a, v in faits:
        premier.setdefault(a, v)
    ident = [_g(p, "nom")]
    if _g(p, "nature") and p["nature"] != "humain":
        ident.append("nature %s" % p["nature"])
    alias = [x for x in (_g(p, "alias") or []) if x and x != _g(p, "nom")]
    if alias:
        ident.append("alias : %s" % ", ".join(alias))
    if premier.get("lien_titulaire"):
        ident.append(premier["lien_titulaire"])
    ident += [_g(p, "fonction") or premier.get("fonction"), _g(p, "organisation") or premier.get("organisation")]
    if premier.get("entite"):
        ident.append("entité %s" % premier["entite"])  # fr-data
    reste = [(a, v) for a, v in faits if a not in IDENTITE]
    reste.sort(key=lambda av: ORDRE_FAITS.index(av[0]) if av[0] in ORDRE_FAITS else len(ORDRE_FAITS))     # tri stable
    sections = [_cap(" · ".join(nettoyer(x) for x in ident if x and nettoyer(x)), CAP_SECTION["identite"]) + ".",
                _liste("faits", ["%s : %s" % (a.replace("_", " "), v) for a, v in reste], CAP_SECTION["faits"]),
                _liste("sujets", [texte_sujet_personne(s) for s in _g(p, "sujets") or []], CAP_SECTION["sujets"]),
                _liste("notes", _g(p, "notes") or [], CAP_SECTION["notes"]),
                _liste("relations", _g(p, "relations") or [], CAP_SECTION["relations"]),
                _liste("groupes", _g(p, "groupes") or [], CAP_SECTION["groupes"]),
                _liste("dossiers ouverts", _g(p, "dossiers") or [], CAP_SECTION["dossiers"]),
                "confiance %s" % p["confiance"] if _g(p, "confiance") else None]
    longs = [x for x in [" · ".join(nettoyer(x) for x in ident if x and nettoyer(x))]
             + ["%s : %s" % (a.replace("_", " "), v) for a, v in reste] + list(_g(p, "relations") or ())
             + [texte_sujet_personne(s) for s in _g(p, "sujets") or []] if x]
    return document("personne", p["id"], sections, n, _g(p, "nom"), "\n\n".join(longs))


def doc_sujet(s, n=MAX_CHARS):
    return document("sujet", s["id"], [_g(s, "libelle"), _g(s, "mots_cles")], n)


def doc_dossier(d, n=MAX_CHARS):
    return document("dossier", d["id"], [_g(d, "titre"), _g(d, "sujet_libelle")], n)


def doc_rule(r, n=MAX_CHARS):
    return document("rule", r["id"], [_g(r, "texte")], n, None, _g(r, "texte"))


def doc_note(x, n=MAX_CHARS):
    return document("note", x["id"], [_g(x, "piece"), _g(x, "texte")], n, _g(x, "piece"), _g(x, "texte"))


def doc_journal(j, n=MAX_CHARS):
    return document("journal", j["id"], [_g(j, "titre"), _g(j, "texte")], n, _g(j, "titre"), _g(j, "texte"))


def doc_proposition(x, n=MAX_CHARS):
    """x: id, destinataires, texte: what was proposed to whom, sent or not."""
    return document("proposition", x["id"], [_g(x, "destinataires"), _g(x, "texte")], n, _g(x, "destinataires"),
                    _g(x, "texte"))


def _memes_mots(a, b):
    return 2 * len(a & b) >= len(a | b) > 0


def dernieres_versions(propositions):
    """The proposals to search, in order, only one of the versions of a same text: the one sent, or else the last; one
    made after the sending is a new text (pur). Two are versions of one another in the same conversation, when they
    answer the same message or share at least half of their words. x: id, canal_id, message_id, texte, envoyee."""
    groupes = []                    # [proposal kept, its words]
    for x in sorted(propositions, key=lambda x: x["id"]):
        mots = frozenset(re.findall(r"\w+", (x["texte"] or "").lower()))
        for g in reversed(groupes):
            if not g[0]["envoyee"] and g[0]["canal_id"] == x["canal_id"] and (
                    (x["message_id"] is not None and x["message_id"] == g[0]["message_id"]) or _memes_mots(mots, g[1])):
                g[:] = [x, mots]
                break
        else:
            groupes.append([x, mots])
    return [g[0] for g in groupes]


def doc_evenement(e, n=MAX_CHARS):
    return document("evenement", e["id"], [_g(e, "sujet"), _g(e, "organisateur_nom")], n)


# ---------------------------------------------------------------- masquage des secrets
MASQUE = "••••"
_QUALIF = r"(?:temporaire|provisoire|initial|actuel|nouveau|temporary|temp|new|current|wifi|wi-fi)"
_LABEL = (r"(?:mot\s+de\s+passe|password|passwd|pwd|mdp|pass|token|secret|api[\s_-]?key|apikey|cl[ée]\s+api|cl[ée]\s+secr[èe]te)")  # fr-data
_RE_ETIQUETTE = re.compile(
    r"(?P<etiq>(?<![\w@.-])" + _LABEL + r"(?:\s+" + _QUALIF + r")?[*_\"'`]*)"
    r"(?P<sep>\s*[:=]\s*|\s+(?:est|is)\s*[:=]?\s*|\s+)(?P<val>[^\s]+)", re.I)
_RE_BEARER = re.compile(r"(?P<etiq>\bbearer)(?P<sep>\s+)(?P<val>[A-Za-z0-9._~+/=-]{8,})", re.I)
_RE_CONNEXION = re.compile(r"(?P<debut>\b[A-Za-z][A-Za-z0-9+.-]*://[^\s:/@]+:)(?P<val>[^\s@/]+)(?P<fin>@)")
_RE_JETON = re.compile(
    r"\beyJ[A-Za-z0-9_-]{6,}\.[A-Za-z0-9_-]{4,}(?:\.[A-Za-z0-9_-]*)?"          # JWT
    r"|\b(?:sk|pk|rk)-[A-Za-z0-9_-]{16,}"                                       # clés d'API de type sk-…
    r"|\b(?:ghp|gho|ghs|ghu|ghr)_[A-Za-z0-9]{20,}|\bgithub_pat_[A-Za-z0-9_]{20,}"  # GitHub
    r"|\b(?:AKIA|ASIA)[0-9A-Z]{16}\b"                                           # AWS
    r"|\bxox[bapors]-[A-Za-z0-9-]{10,}")                                        # Slack
_RE_IDENTIFIANT = re.compile(
    r"(?P<id>\b(?:identifiant|login|username|user|utilisateur|id)\s*[:=]\s*[^\s,;/|]+)"
    r"(?P<sep>\s*(?:[/|;,]|\bet\b|\band\b)\s*)(?P<val>[^\s,;/|]{6,})", re.I)
_RE_LONG = re.compile(r"[A-Za-z0-9+/_=-]{32,}")
_STOP_APRES_ETIQUETTE = {"de", "du", "des", "d", "le", "la", "les", "l", "un", "une", "pour", "que", "qui", "quoi", "à", "a", "au",  # fr-data
                         "aux", "et", "ou", "ne", "n", "pas", "sur", "dans", "par", "avec", "sans", "en", "ce", "cette", "ces",
                         "of", "the", "to", "for", "and", "or", "in", "on", "your", "my", "our", "ton", "ta", "tes", "votre",
                         "vos", "son", "sa", "ses", "mon", "ma", "mes", "notre", "nos", "leur", "est", "is", "was", "sont",
                         "nécessaire", "necessaire", "requis", "oublié", "oublie", "perdu", "changé", "change", "expiré",  # fr-data
                         "expire", "reçu", "recu", "envoyé", "envoye", "bien", "déjà", "deja", "aussi", "car", "mais"}  # fr-data


def _decouper_val(val):
    """(ouvrants, cœur, fermants) d'une valeur : on garde la ponctuation autour du secret."""
    m = re.match(r"^([\"'`<(\[*_]*)(.*?)([\"'`>)\]*_.,;:]*)$", val, re.S)
    return m.group(1), m.group(2), m.group(3)


def _remplacer_etiquette(m):
    ouvr, coeur, ferm = _decouper_val(m.group("val"))
    if not coeur or set(coeur) <= set(MASQUE):
        return m.group(0)
    if not re.search(r"[:=]|\b(?:est|is)\b", m.group("sep"), re.I) and coeur.lower().rstrip("'’") in _STOP_APRES_ETIQUETTE:
        return m.group(0)                      # « mot de passe de la box » : ce n'est pas une valeur, on ne masque que sur un séparateur
    if re.fullmatch(r"\s+(?:est|is)\s*", m.group("sep"), re.I) and coeur.lower() in ("le", "la", "l", "un", "une", "the", "a"):
        return m.group(0)
    return m.group("etiq") + m.group("sep") + ouvr + MASQUE + ferm


def _mot_long(m):
    mot = m.group(0)
    if re.fullmatch(r"[0-9a-fA-F]{32,}", mot):
        return MASQUE
    if mot.count("-") + mot.count("_") >= 3 and not (re.search(r"[A-Z]", mot) and re.search(r"[a-z]", mot) and re.search(r"\d", mot)):
        return mot                             # slug / identifiant lisible
    if re.search(r"[A-Z]", mot) and re.search(r"[a-z]", mot) and re.search(r"\d", mot):
        return MASQUE
    return mot


def masquer_secrets(texte):
    """Texte où les secrets reconnaissables sont remplacés par `••••` (l'étiquette ou l'identifiant sont conservés). PUR.
    Couvre : chaînes de connexion `://user:pass@`, jetons reconnaissables (JWT `eyJ…`, `sk-…`, `ghp_…`, `AKIA…`, `xox?-…`),
    `bearer X`, étiquettes (mot de passe, password, passwd, pwd, mdp, pass, token, secret, api key, clé API) suivies de `:`, `=`,
    `est` ou d'une espace et d'une valeur, `identifiant : X / valeur` (la valeur masquée), suites hex ou base64 de 32 caractères
    et plus hors URL. Les faux positifs sont préférés aux fuites. Idempotent. Protège les EXTRAITS, pas la lecture à la source."""
    if not texte:
        return texte
    t = _RE_CONNEXION.sub(lambda m: m.group("debut") + MASQUE + m.group("fin"), texte)
    t = _RE_JETON.sub(MASQUE, t)
    t = _RE_BEARER.sub(lambda m: m.group("etiq") + m.group("sep") + MASQUE, t)
    t = _RE_ETIQUETTE.sub(_remplacer_etiquette, t)

    def identifiant(m):
        ouvr, coeur, ferm = _decouper_val(m.group("val"))
        if set(coeur) <= set(MASQUE) or not (re.search(r"\d", coeur) or re.search(r"[^\w.\-@]", coeur)
                                            or (re.search(r"[A-Z]", coeur) and re.search(r"[a-z]", coeur))):
            return m.group(0)                  # un mot ordinaire après « identifiant : X / », pas un mot de passe
        return m.group("id") + m.group("sep") + ouvr + MASQUE + ferm
    t = _RE_IDENTIFIANT.sub(identifiant, t)
    # suites longues, mot par mot, hors URL / chemins de fichiers
    sortie, dernier = [], 0
    for m in re.finditer(r"\S+", t):
        mot = m.group(0)
        if "://" in mot or mot.startswith(("/", "~", "www.")) or "\\" in mot:
            continue
        nouveau = _RE_LONG.sub(lambda x: _mot_long(x) if not re.match(r"[./~]", mot[max(0, x.start() - 1):x.start()] or " ") else x.group(0), mot)
        if nouveau != mot:
            sortie.append(t[dernier:m.start()])
            sortie.append(nouveau)
            dernier = m.end()
    sortie.append(t[dernier:])
    return "".join(sortie)


# ---------------------------------------------------------------- décision d'indexation
def decision_indexation(hash_existant, hash_nouveau):
    """'nouveau' (rien d'indexé), 'modifie' (hash différent), 'inchange'."""
    if hash_existant is None:
        return "nouveau"
    return "inchange" if hash_existant == hash_nouveau else "modifie"


def plan_indexation(documents, existants):
    """documents : liste ordonnée de docs (priorité décroissante) ; existants : {(table, id): hash}.
    Rend (a_faire, comptes, orphelins) : a_faire = docs nouveaux ou modifiés (les modifiés d'abord, ordre conservé),
    orphelins = clés indexées dont l'objet n'existe plus (ou n'est plus indexable)."""
    vus, modifies, nouveaux = set(), [], []
    comptes = {"nouveau": 0, "modifie": 0, "inchange": 0}
    for d in documents:
        cle = (d["table"], d["id"])
        vus.add(cle)
        etat = decision_indexation(existants.get(cle), d["hash"])
        comptes[etat] += 1
        if etat == "modifie":
            modifies.append(d)
        elif etat == "nouveau":
            nouveaux.append(d)
    return modifies + nouveaux, comptes, sorted(set(existants) - vus)


def decouper_lots(elements, taille):
    taille = max(1, int(taille))
    return [elements[i:i + taille] for i in range(0, len(elements), taille)]


def budget_restant(budget_s, ecoule_s):
    """Secondes encore utilisables (jamais négatif). budget_s None : sans limite (float('inf'))."""
    if budget_s is None:
        return float("inf")
    return max(0.0, budget_s - ecoule_s)


def budget_passe(dans_creneau, plafond_s, restant_s):
    """Budget d'indexation d'une passe de collecte : le plafond, un quart hors créneau (what is new at night is found at
    night), toujours borné par le temps restant à la passe."""
    base = plafond_s if dans_creneau else plafond_s / 4.0
    return max(0.0, min(base, restant_s))


# ---------------------------------------------------------------- vecteurs
def normaliser(v):
    """array('f') de norme 1 (le vecteur nul reste nul)."""
    n = sum(x * x for x in v) ** 0.5
    return array("f", v) if n == 0 else array("f", (x / n for x in v))


def vers_octets(v):
    return array("f", v).tobytes()


def depuis_octets(b):
    a = array("f")
    a.frombytes(bytes(b))
    return a


def produit_scalaire(a, b):
    """Cosinus si les deux vecteurs sont normalisés."""
    return math.sumprod(a, b)


def cosinus(requete, lignes):
    """{key: {rank: cosine}}: how close each passage of each object is to the question (pur). `lignes`: (key, rank of the
    passage or None for the head, bytes of the vector)."""
    sortie = {}
    for cle, rang, octets in lignes:
        sortie.setdefault(cle, {})[rang] = produit_scalaire(requete, depuis_octets(octets))
    return sortie


def ordonner(scores, limite, facteur=None):
    """[(score, key)] from {key: score}, best first, at most `limite`, the factor applied (pur)."""
    return heapq.nlargest(limite, ((s * (facteur(c) if facteur else 1.0), c) for c, s in scores.items()),
                          key=lambda x: x[0])


FACTEUR_AUTOMATE = 0.5


# fr-data: words that say nothing of what is looked for, without accents, French and English
MOTS_VIDES = frozenset("""
avec dans pour dont plus sont cette cela nous vous elle leur mais que qui quoi les des une est pas sur par aux ces ses mes
nos son ont ete etait avait avoir etre fait faire moi toi lui eux tout tous toute toutes alors donc ils elles on je tu il
le la un de du et ou en au se sa ma ta ne si ce comment quand quel quelle quels quelles
the and for that this with from have will your about what when where who which was were are is it of to in on at by an as be
do does did has had not""".split())
MAX_MOTS = 24


def sans_accent(texte):
    t = (texte or "").lower()
    return t if t.isascii() else re.sub("[\u0300-\u036f]+", "", unicodedata.normalize("NFD", t))


def mots_utiles(texte, maximum=MAX_MOTS):
    """The words of a question that count (pur): no accent, no empty word, no plural mark, each once. A word of two
    letters counts when it is a number or written in capitals."""
    sortie = []
    for w in re.findall(r"\w+", texte or "", flags=re.UNICODE):
        m = sans_accent(w)
        sigle = len(w) > 1 and w.isupper() and not texte.isupper()             # "IT" is not "it"
        if len(m) < 2 or (not sigle and (m in MOTS_VIDES or (len(m) == 2 and not w.isdigit()))):
            continue
        m = m[:-1] if len(m) > 4 and m[-1] in "sx" else m
        if m not in sortie:
            sortie.append(m)
    return sortie[:maximum]


def _entier(mot):
    """A short word is looked for as it is; a longer one, by its beginning (its plural, its feminine)."""
    return len(mot) < 4


def requete_lexicale(mots):
    """The FTS5 query of these words, any of them (pur)."""
    return " OR ".join('"%s"%s' % (m, "" if _entier(m) else "*") for m in mots)


def poids_des_mots(nombres, total):
    """{word: weight} from {word: how many messages hold it} (pur): a rare word counts, an ordinary one hardly does."""
    return {m: math.log(1 + total / (1 + n)) for m, n in nombres.items()}


class Mots:
    """The words of a question and what each weighs; `part(texte)`: the share of that weight a text holds, from 0 to 1."""

    def __init__(self, poids, entiers=False):
        """`entiers`: the word itself or its plural, not any word that begins like it."""
        self.total = sum(poids.values())
        fin = lambda m: r"(?:s|x|es)?\b" if entiers else r"\b" if _entier(m) else ""
        self.poids = [(m, re.compile(r"\b%s%s" % (re.escape(m), fin(m))), w) for m, w in poids.items()]

    def part(self, texte):
        if not self.total:
            return 0.0
        t = sans_accent(texte)
        return sum(w for m, motif, w in self.poids if m in t and motif.search(t)) / self.total


def noms_composes(texte):
    """The names written with a hyphen ("Far-It"), each as a pattern: all its parts, in order, joined, hyphenated or apart
    (pur)."""
    return [re.compile(r"\b%s(?:s|x|es)?\b" % r"[-\s]?".join(map(re.escape, n.split("-"))))
            for n in re.findall(r"\w+(?:-\w+)+", sans_accent(texte))]


POIDS_MOTS = 1.0            # what all the words of the question are worth together: as much as the best cosine


def echelle(valeurs):
    """(low, high) of the cosines of a question (pur): its median and its best. The model keeps them all in a narrow
    band, so a cosine means something only next to the others."""
    if not valeurs:
        return 0.0, 1.0
    v = sorted(valeurs)
    return v[len(v) // 2], v[-1]


def a_l_echelle(cosinus_, echelle_):
    """A cosine brought between 0 (the median of the question, or less) and 1 (its best) (pur)."""
    bas, haut = echelle_
    return max(0.0, (cosinus_ - bas) / (haut - bas)) if haut > bas else 0.0


def noter(cosinus_, textes, mots, echelle_):
    """(score, rank of the passage to show) of an object (pur): its best passage, by what it means and the words it holds.
    `cosinus_`: {rank or None: cosine}; `textes`: {rank or None: text}. The words of a head count only when it has no
    passage: a long text holds many words, close to nothing."""
    cles = set(cosinus_) | set(textes)
    seul = not any(k is not None for k in cles)
    notes = {}
    for k in cles:
        c = cosinus_.get(k, cosinus_.get(None))         # a passage without a vector yet: that of the head
        sens = a_l_echelle(c, echelle_) if c is not None else 0.0
        notes[k] = sens + (POIDS_MOTS * mots.part(textes.get(k, "")) if k is not None or seul else 0.0)
    if not notes:
        return 0.0, None
    rangs = [k for k in notes if k is not None]
    return max(notes.values()), max(rangs, key=lambda k: (notes[k], -k)) if rangs else None


# ---------------------------------------------------------------- couverture locale
COUVERTURE_RECENTE_J = 90   # couverture considérée récente sans borne `--depuis` (jours)


def couverture_recherche(comptes, depuis_utc=None, maintenant_utc=None, recent_jours=COUVERTURE_RECENTE_J):
    """Comptes dont la couverture locale peut être incomplète pour une recherche (pur).

    `comptes` : liste de dicts `{compte, couvert_depuis, ...}` où `couvert_depuis` est l'horodatage UTC ISO du plus
    ancien message stocké pour ce compte (ou `None` si aucun message n'est stocké).
    - Un compte sans message (`couvert_depuis` absent) n'est jamais signalé.
    - Avec `depuis_utc` : signale tout compte dont `couvert_depuis` est postérieur à `depuis_utc`.
    - Sans `depuis_utc` : signale tout compte dont `couvert_depuis` est plus récent que
      `maintenant_utc - recent_jours` (si `maintenant_utc` est fourni).
    Rend la sous-liste des comptes concernés, dans le même ordre.
    """
    borne = temps.analyser(depuis_utc) if depuis_utc else None
    seuil = (temps.analyser(maintenant_utc) - timedelta(days=int(recent_jours))) if (borne is None and maintenant_utc) else None
    signales = []
    for c in comptes or ():
        depuis = c.get("couvert_depuis")
        if not depuis:
            continue
        t = temps.analyser(depuis)
        if borne is not None:
            if t > borne:
                signales.append(dict(c))
        elif seuil is not None and t > seuil:
            signales.append(dict(c))
    return signales

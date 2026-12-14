"""The schema is one chain of migrations (assistant/noyau/schema.py): every database reaches the same tables.

Pure: the migrations run through the real `depot.migrer` against `Modele`, a small in-memory model of the statements
they use (tables and their columns, indexes, views, triggers, `PRAGMA user_version`). No SQLite database is opened.
A migration that uses a statement the model does not know fails here: extend the model with that statement.

TABLES, INDEX, VIEW and TRIGGER are the shape after the latest migration: a new migration updates them.
"""
import copy
import hashlib
import re
import unittest

from assistant.noyau import depot, schema

# sha256 of the schema Visum 0.3.2 shipped (its `MIGRATIONS[1]`): MIGRATIONS[BASE] must stay that text, byte for byte.
EMPREINTE_0_3_2 = "963068f56fc339d095c39dfcf25ebe2676e2e89a7aafaa170ac0ca8506a13d20"
TABLES_AJOUTEES_APRES_0_3_2 = {"secret", "depot_poste", "depot_agent", "sujet_depot", "follow_rule", "personne_distincte", "rule", "rule_shown",
                               "embedding_objet", "embedding_passage",
                               "rule_target", "wake_pace", "qualification_differee"}

TABLES = {
    'agenda_lien': (
        'id', 'cree_le', 'bloc_evenement_id', 'invitation_evenement_id', 'statut', 'retrait_propose_le', 'retire_le',
        'raison', 'parole_id', 'par'
    ),
    'canal': (
        'id', 'cree_le', 'systeme', 'type', 'ref_externe', 'titre', 'chaud_jusqu_a', 'reactif_jusqu_a', 'compte_id',
        'espace_id', 'outil', 'droits'
    ),
    'canal_garde': (
        'id', 'cree_le', 'canal_id', 'type', 'valeur', 'parole_id', 'valide_du', 'valide_au', 'remplace_id'
    ),
    'canal_membre': ('id', 'cree_le', 'canal_id', 'personne_id', 'mail', 'nom', 'attendu', 'vu_le', 'parti_le', 'ref_compte'),
    'compte': ('id', 'cree_le', 'slug', 'espace_id', 'provider', 'identifiant', 'envoi_mode', 'actif'),
    'confiance': (
        'id', 'cree_le', 'personne_id', 'niveau', 'raison', 'source', 'parole_id', 'valide_du', 'valide_au',
        'remplace_id'
    ),
    'curseur': ('id', 'cree_le', 'systeme', 'cle', 'valeur', 'maj_le', 'compte_id'),
    'decision': (
        'id', 'cree_le', 'texte', 'categorie', 'portee_table', 'portee_id', 'parole_id', 'ticket', 'dite_le',
        'valide_du', 'valide_au', 'remplace_id'
    ),
    'depot': (
        'id', 'cree_le', 'nom', 'chemin', 'traite', 'indices', 'valide_du', 'valide_au', 'remplace_id',
        'statut_routage'
    ),
    'depot_agent': (
        'id', 'cree_le', 'depot_id', 'role', 'adresse', 'fil', 'note', 'source', 'parole_id', 'valide_du',
        'valide_au', 'remplace_id'
    ),
    'depot_poste': (
        'id', 'cree_le', 'depot_id', 'poste', 'ordre', 'chemin', 'coche_annuaire', 'nom_annuaire', 'outil', 'modele',
        'note', 'source', 'parole_id', 'valide_du', 'valide_au', 'remplace_id'
    ),
    'dossier': (
        'id', 'cree_le', 'titre', 'sujet_id', 'etat', 'echeance', 'ne_jamais_relancer', 'ouvert_le', 'clos_le'
    ),
    'dossier_etat': ('id', 'cree_le', 'dossier_id', 'etat', 'le', 'par', 'raison', 'parole_id'),
    'dossier_personne': ('id', 'cree_le', 'dossier_id', 'personne_id', 'role'),
    'embedding': ('id', 'cree_le', 'objet_table', 'objet_id', 'modele', 'dim', 'hash_texte', 'vecteur', 'maj_le'),
    'embedding_etat': ('cle', 'valeur', 'maj_le'),
    'embedding_objet': ('objet_table', 'objet_id', 'modele', 'source', 'passages'),
    'embedding_passage': ('id', 'objet_table', 'objet_id', 'modele', 'rang', 'hash_texte', 'vecteur'),
    'envoi': (
        'id', 'cree_le', 'proposition_id', 'message_id', 'canal_id', 'ref_message', 'mode', 'marque', 'mandat_id',
        'regle_mode_id', 'parole_id', 'taille', 'http', 'le', 'simule', 'type', 'evenement_id', 'operation',
        'cle_agenda', 'cle_mail', 'compte_id', 'espace_id'
    ),
    'espace': ('id', 'cree_le', 'slug', 'nom', 'categorie', 'actif'),
    'evenement': (
        'id', 'cree_le', 'ref_evenement', 'ical_uid', 'sujet', 'debut', 'fin', 'organisateur_id', 'organisateur_nom',
        'en_ligne', 'annule', 'modifie_source_le', 'dossier_id', 'signature', 'reponse_titulaire', 'est_organisateur',
        'montre_comme', 'toute_journee', 'type_evenement', 'signature_agenda', 'bloc', 'vu_le', 'agenda_id',
        'agenda_nom', 'canal_id', 'compte_id', 'espace_id'
    ),
    'evenement_participant': ('id', 'cree_le', 'evenement_id', 'personne_id', 'nom', 'mail', 'reponse', 'role'),
    'fait_personne': (
        'id', 'cree_le', 'personne_id', 'attribut', 'valeur', 'source', 'preuve', 'parole_id', 'valide_du',
        'valide_au', 'remplace_id'
    ),
    'follow_rule': (
        'id', 'cree_le', 'axe', 'cible', 'personne_id', 'canal_id', 'sujet_id', 'compte_id', 'niveau', 'parole_id',
        'valide_du', 'valide_au', 'remplace_id', 'regle_urgence_id'
    ),
    'fusion_personne': ('id', 'cree_le', 'garde_id', 'absorbe_id', 'par', 'parole_id', 'a_sec', 'deplacements'),
    'groupe': ('id', 'cree_le', 'slug', 'nom'),
    'groupe_membre': (
        'id', 'cree_le', 'groupe_id', 'personne_id', 'parole_id', 'valide_du', 'valide_au', 'remplace_id'
    ),
    'historique': ('id', 'cree_le', 'table_nom', 'ligne_id', 'champ', 'avant', 'apres', 'par', 'parole_id', 'le'),
    'identite': (
        'id', 'cree_le', 'personne_id', 'systeme', 'type', 'valeur', 'valide_du', 'valide_au', 'remplace_id', 'outil',
        'espace_id', 'compte_id'
    ),
    'journal': (
        'id', 'cree_le', 'le', 'type', 'titre', 'texte', 'personne_id', 'dossier_id', 'sujet_id', 'message_id',
        'parole_id', 'ticket'
    ),
    'journal_personne': ('id', 'cree_le', 'journal_id', 'personne_id'),
    'lecon': ('id', 'cree_le', 'texte', 'categorie', 'journal_id', 'parole_id', 'statut', 'obsolete_le'),
    'lien': ('id', 'cree_le', 'objet_table', 'objet_id', 'systeme', 'type', 'valeur', 'libelle'),
    'mandat': (
        'id', 'cree_le', 'titre', 'texte', 'origine', 'etat', 'parole_id', 'actif_du', 'expire_le', 'supervision',
        'justification', 'ticket', 'engagement'
    ),
    'mandat_etat': ('id', 'cree_le', 'mandat_id', 'etat', 'le', 'par', 'parole_id', 'raison'),
    'message': (
        'id', 'cree_le', 'canal_id', 'ref_message', 'ref_conversation', 'internet_message_id', 'repond_a_id',
        'auteur_personne_id', 'auteur_nom', 'auteur_mail', 'de_titulaire', 'recu_le', 'objet', 'corps_texte',
        'a_pieces', 'sujet_id', 'dossier_id', 'urgence', 'regle_urgence_id', 'statut', 'echeance_relance', 'passe_id',
        'sujet_source', 'emetteur', 'reveil_reporte_le', 'reveil_reporte_info', 'source_class',
        'meeting_response', 'regle_suivi_id'
    ),
    'message_destinataire': ('id', 'cree_le', 'message_id', 'personne_id', 'nom', 'mail', 'role'),
    'message_fts': ('objet', 'corps_texte'),
    'message_reaction': (
        'id', 'cree_le', 'message_id', 'reaction', 'compte_id', 'nom', 'personne_id', 'emetteur', 'le', 'vu_le',
        'retiree_le'
    ),
    'message_statut': ('id', 'cree_le', 'message_id', 'statut', 'le', 'par', 'raison', 'parole_id'),
    'note': (
        'id', 'cree_le', 'objet_table', 'objet_id', 'texte', 'auteur', 'source', 'parole_id', 'valide_du',
        'valide_au', 'remplace_id'
    ),
    'parole': (
        'id', 'cree_le', 'canal_fil', 'canal_msg', 'auteur', 'dite_le', 'citation', 'statut_verif', 'verifiee_le',
        'source', 'ref_externe'
    ),
    'passe': ('id', 'cree_le', 'debut', 'fin', 'connecteur', 'nouveaux', 'erreurs', 'mode', 'compte_id'),
    'personne': (
        'id', 'cree_le', 'slug', 'nom', 'nature', 'categorie', 'est_titulaire', 'archive_le', 'fusionnee_dans_id'
    ),
    'personne_alias': ('id', 'cree_le', 'personne_id', 'alias', 'alias_normalise', 'origine', 'parole_id'),
    'personne_distincte': ('id', 'cree_le', 'personne_a_id', 'personne_b_id', 'par'),
    'personne_sujet': (
        'id', 'cree_le', 'personne_id', 'sujet_id', 'role', 'source', 'valide_du', 'valide_au', 'remplace_id'
    ),
    'piece': ('id', 'cree_le', 'message_id', 'ref_piece', 'nom', 'type', 'taille', 'lue_le', 'genre'),
    'preflight': (
        'id', 'cree_le', 'expire_le', 'action', 'canal_id', 'destinataires', 'sujet_id', 'sujet_texte', 'engagement',
        'message_id', 'contexte', 'mode', 'etat', 'texte_sha256', 'texte_confirme', 'confirme_le', 'consomme_le',
        'envoi_id', 'par', 'evenement_id', 'messages_vus', 'relu_le', 'a_reconfirmer', 'mail_operation',
        'destinataires_mail', 'objet_confirme', 'pieces_jointes', 'mail_sha256', 'compte_id', 'espace_id'
    ),
    'proposition': (
        'id', 'cree_le', 'message_id', 'canal_id', 'destinataires', 'texte', 'options', 'regle_mode_id',
        'envoi_calcule', 'marque_calculee', 'jugement_auto', 'jugement_raison', 'action', 'canal_fil', 'canal_msg',
        'etat', 'tone_check'
    ),
    'qualification_differee': (
        'id', 'cree_le', 'preflight_id', 'envoi_id', 'type', 'personne_id', 'identifiant', 'libelle', 'espace_id',
        'levee_le'
    ),
    'reglage': ('id', 'cree_le', 'cle', 'valeur', 'maj_le', 'parole_id'),
    'regle_mode': (
        'id', 'cree_le', 'mandat_id', 'canal_id', 'canal_type', 'personne_id', 'groupe_id', 'sujet_id', 'envoi',
        'marque', 'texte_marque', 'defaut_systeme', 'compte_id', 'espace_id', 'outil'
    ),
    'regle_urgence': (
        'id', 'cree_le', 'type', 'personne_id', 'motif', 'effet', 'parole_id', 'valide_du', 'valide_au', 'remplace_id'
    ),
    'relation': (
        'id', 'cree_le', 'de_personne_id', 'vers_personne_id', 'type', 'source', 'parole_id', 'valide_du',
        'valide_au', 'remplace_id'
    ),
    'reponse_titulaire': (
        'id', 'cree_le', 'proposition_id', 'reponse', 'texte_final', 'parole_id', 'verdict', 'remarque'
    ),
    'reunion_decision': (
        'id', 'cree_le', 'cle', 'evenement_id', 'ical_uid', 'decision', 'raison', 'source', 'parole_id', 'valide_du',
        'valide_au', 'remplace_id'
    ),
    'reveil': (
        'id', 'cree_le', 'le', 'agent', 'motif', 'detail', 'notify_ok', 'notify_detail', 'pris_en_compte_le', 'suite'
    ),
    'reveil_message': ('id', 'cree_le', 'reveil_id', 'message_id'),
    'rule': (
        'id', 'cree_le', 'texte', 'citation', 'moments', 'source', 'parole_id', 'dite_le', 'fin_le', 'rang', 'ticket',
        'a_trier', 'retiree_le', 'remplacee_par_id', 'origine_table', 'origine_id', 'categorie'
    ),
    'rule_shown': ('id', 'cree_le', 'rule_id', 'moment', 'proposition_id'),
    'rule_target': (
        'id', 'cree_le', 'rule_id', 'personne_id', 'groupe_id', 'sujet_id', 'canal_id', 'canal_type', 'compte_id',
        'espace_id', 'dossier_id', 'message_id'
    ),
    'secret': ('id', 'provider', 'compte', 'nature', 'valeur', 'source', 'cree_le', 'maj_le'),
    'signal_apprentissage': ('id', 'cree_le', 'cle', 'famille', 'etat', 'jusqu_a', 'raison', 'emis_le', 'maj_le'),
    'style_titulaire': (
        'id', 'cree_le', 'personne_id', 'groupe_id', 'canal_type', 'canal_id', 'sujet_id', 'tutoiement', 'registre',
        'longueur', 'ouverture', 'cloture', 'emojis', 'langue', 'notes', 'exemples', 'confiance', 'source', 'statut',
        'parole_id', 'valide_du', 'valide_au', 'remplace_id'
    ),
    'sujet': ('id', 'cree_le', 'slug', 'libelle', 'depot_id', 'perimetre', 'projet_tracker', 'mots_cles'),
    'sujet_depot': (
        'id', 'cree_le', 'sujet_id', 'depot_id', 'rang', 'raison', 'source', 'parole_id', 'valide_du', 'valide_au',
        'remplace_id'
    ),
    'wake_pace': (
        'id', 'cree_le', 'axe', 'cible', 'canal_id', 'sujet_id', 'compte_id', 'minutes', 'raison', 'par', 'fin_le',
        'arrete_le'
    ),
}
INDEX = (
    'agenda_lien_inv', 'agenda_lien_u', 'alias_norm', 'canal_compte', 'canal_espace', 'canal_membre_c',
    'compte_espace', 'confiance_pers', 'depot_agent_depot', 'depot_poste_depot', 'embedding_modele', 'embedding_passage_u', 'embedding_u',
    'envoi_agenda_en_cours', 'envoi_agenda_evt', 'envoi_mail_cle', 'envoi_mail_en_cours', 'envoi_reel_unique',
    'envoi_ref', 'evenement_canal', 'evenement_espace', 'fait_pers', 'follow_rule_actives', 'fusion_personne_absorbe', 'historique_l',
    'identite_val', 'lien_objet', 'lien_valeur', 'message_canal', 'message_conv', 'message_destinataire_m',
    'message_destinataire_p', 'message_destinataire_u', 'message_emetteur_i', 'message_reaction_m', 'message_reporte',
    'message_statut_i', 'message_statut_m', 'note_objet', 'preflight_envoi', 'preflight_etat',
    'qualification_differee_active', 'qualification_differee_pers', 'reunion_decision_cle',
    'reunion_decision_evt', 'rule_origine', 'rule_shown_proposition', 'rule_shown_rule', 'rule_target_rule', 'signal_apprentissage_etat', 'style_titulaire_en_cours', 'style_titulaire_perimetre',
    'style_titulaire_personne', 'sujet_depot_depot', 'sujet_depot_sujet'
)
VIEW = ('v_a_reevaluer', 'v_candidats', 'v_derniere_interaction', 'v_index', 'v_matrice', 'v_registre')
TRIGGER = (
    'decision_lecture_seule_delete', 'decision_lecture_seule_insert', 'decision_lecture_seule_update',
    'lecon_lecture_seule_delete', 'lecon_lecture_seule_insert', 'lecon_lecture_seule_update',
    'message_ai', 'message_au', 'regle_urgence_lecture_seule_delete', 'regle_urgence_lecture_seule_insert',
    'regle_urgence_lecture_seule_update'
)

ATTENDU = {"table": TABLES, "index": INDEX, "view": VIEW, "trigger": TRIGGER}


# ---------------------------------------------------------------- the model
class Curseur:
    def __init__(self, lignes=()):
        self.lignes = list(lignes)

    def fetchone(self):
        return self.lignes[0] if self.lignes else None

    def fetchall(self):
        return list(self.lignes)


_NOM = r'"?(\w+)"?'
_CONTRAINTES = ("PRIMARY", "UNIQUE", "CHECK", "FOREIGN", "CONSTRAINT")


def _morceaux(corps):
    """Split a column list at its top-level commas (parentheses and quotes respected)."""
    out, cur, prof, quote = [], "", 0, None
    for c in corps:
        if quote:
            quote = None if c == quote else quote
        elif c in "'\"":
            quote = c
        elif c == "(":
            prof += 1
        elif c == ")":
            prof -= 1
        elif c == "," and prof == 0:
            out.append(cur)
            cur = ""
            continue
        cur += c
    return out + [cur]


def sans_commentaires(sql):
    """The statement without its `-- …` comments (quoted text kept)."""
    out, quote, i = "", None, 0
    while i < len(sql):
        c = sql[i]
        if quote:
            quote = None if c == quote else quote
        elif c in "'\"":
            quote = c
        elif sql.startswith("--", i):
            i = sql.find("\n", i)
            if i < 0:
                break
            continue
        out += c
        i += 1
    return out


def colonnes(corps):
    """Column names of a CREATE TABLE body (table constraints left out)."""
    noms = []
    for m in _morceaux(corps):
        mot = re.match(r'\s*"?(\w+)"?', m)
        if mot and mot.group(1).upper() not in _CONTRAINTES:
            noms.append(mot.group(1))
    return noms


class Modele:
    """What a SQLite database would hold after the statements it is given; refuses any statement it does not model."""

    def __init__(self, version=0):
        self.etat = {"version": version, "table": {}, "index": {}, "view": set(), "trigger": set(),
                     "sql": {}}
        self.sauve = None
        self.journal = []

    # the shape, comparable with ATTENDU
    def forme(self):
        e = self.etat
        return {"table": {t: tuple(c) for t, c in e["table"].items()}, "index": tuple(sorted(e["index"])),
                "view": tuple(sorted(e["view"])), "trigger": tuple(sorted(e["trigger"]))}

    def ddl(self):
        return [s for s in self.journal if re.match(r"(CREATE|ALTER|DROP)\b", s, re.I)]

    def _table(self, nom):
        if nom not in self.etat["table"]:
            raise AssertionError("no such table: %s" % nom)
        return self.etat["table"][nom]

    def execute(self, sql, params=()):
        s = sans_commentaires(sql).strip().rstrip(";").strip()
        self.journal.append(s)
        u = re.sub(r"\s+", " ", s).upper()
        e = self.etat
        if u == "PRAGMA USER_VERSION":
            return Curseur([(e["version"],)])
        m = re.fullmatch(r"PRAGMA USER_VERSION ?= ?(\d+)", u)
        if m:
            e["version"] = int(m.group(1))
            return Curseur()
        if u in ("PRAGMA FOREIGN_KEYS=OFF", "PRAGMA FOREIGN_KEYS=ON", "PRAGMA FOREIGN_KEY_CHECK"):
            return Curseur()
        m = re.fullmatch(r"PRAGMA TABLE_INFO\(" + _NOM + r"\)", s, re.I)
        if m:
            return Curseur((i, c, "", 0, None, 0) for i, c in enumerate(e["table"].get(m.group(1), [])))
        if u == "BEGIN IMMEDIATE":
            self.sauve = copy.deepcopy(e)
            return Curseur()
        if u in ("COMMIT", "ROLLBACK"):
            if u == "ROLLBACK" and self.sauve is not None:
                self.etat = self.sauve
            self.sauve = None
            return Curseur()
        if s == depot.SQL_TABLES:
            return Curseur((t,) for t in e["table"])
        m = re.fullmatch(r"SELECT sql FROM sqlite_master WHERE type='table' AND name='(\w+)'", s)
        if m:
            return Curseur([(e["sql"][m.group(1)],)] if m.group(1) in e["sql"] else [])
        m = re.match(r"INSERT (?:OR \w+ )?INTO " + _NOM, s, re.I)
        if m:
            self._table(m.group(1))
            return Curseur()
        # the model holds no rows: a data migration reads an empty table and deletes/updates nothing
        m = re.match(r"(?:SELECT .+? FROM|DELETE FROM|UPDATE) " + _NOM, s, re.I | re.S)
        if m:
            self._table(m.group(1))
            return Curseur()
        m = re.match(r"CREATE VIRTUAL TABLE (IF NOT EXISTS )?" + _NOM + r" USING fts5\s*\((.*)\)$", s, re.I | re.S)
        if m:
            if m.group(2) not in e["table"]:
                e["table"][m.group(2)] = [a.strip() for a in _morceaux(m.group(3)) if "=" not in a]
            return Curseur()
        m = re.match(r"CREATE TABLE (IF NOT EXISTS )?" + _NOM + r"\s*\((.*)\)$", s, re.I | re.S)
        if m:
            if m.group(2) in e["table"]:
                if not m.group(1):
                    raise AssertionError("table already exists: %s" % m.group(2))
            else:
                e["table"][m.group(2)] = colonnes(m.group(3))
                e["sql"][m.group(2)] = s
            return Curseur()
        m = re.match(r"CREATE (?:UNIQUE )?INDEX (IF NOT EXISTS )?" + _NOM + " ON " + _NOM, s, re.I)
        if m:
            self._table(m.group(3))
            if m.group(2) in e["index"] and not m.group(1):
                raise AssertionError("index already exists: %s" % m.group(2))
            e["index"][m.group(2)] = m.group(3)
            return Curseur()
        m = re.match(r"CREATE (VIEW|TRIGGER) " + _NOM, s, re.I)
        if m:
            e[m.group(1).lower()].add(m.group(2))
            return Curseur()
        m = re.fullmatch(r"ALTER TABLE " + _NOM + " RENAME TO " + _NOM, s, re.I)
        if m:
            self._table(m.group(1))
            if m.group(2) in e["table"]:
                raise AssertionError("table already exists: %s" % m.group(2))
            e["table"][m.group(2)], e["sql"][m.group(2)] = e["table"].pop(m.group(1)), e["sql"].pop(m.group(1))
            e["index"] = {i: m.group(2) if t == m.group(1) else t for i, t in e["index"].items()}
            return Curseur()
        m = re.fullmatch("DROP TABLE " + _NOM, s, re.I)
        if m:
            self._table(m.group(1))
            del e["table"][m.group(1)], e["sql"][m.group(1)]
            e["index"] = {i: t for i, t in e["index"].items() if t != m.group(1)}
            return Curseur()
        m = re.fullmatch(r"ALTER TABLE " + _NOM + r" RENAME COLUMN " + _NOM + " TO " + _NOM, s, re.I)
        if m:
            cols = self._table(m.group(1))
            if m.group(2) not in cols or m.group(3) in cols:
                raise AssertionError("cannot rename %s.%s to %s" % m.groups())
            cols[cols.index(m.group(2))] = m.group(3)
            return Curseur()
        m = re.match(r"ALTER TABLE " + _NOM + r" ADD COLUMN " + _NOM, s, re.I)
        if m:
            cols = self._table(m.group(1))
            if m.group(2) in cols:
                raise AssertionError("duplicate column: %s.%s" % m.groups())
            cols.append(m.group(2))
            return Curseur()
        raise AssertionError("statement not modelled: %s" % s[:120])


def base_0_3_2():
    """A database as Visum 0.3.2 left it: its schema, `user_version` 1."""
    con = Modele()
    for instr in schema.instructions(schema.MIGRATIONS[schema.BASE]):
        con.execute(instr)
    con.etat["version"] = schema.VERSION_0_3_2
    con.journal = []
    return con


def base_a_jour():
    con = Modele()
    depot.migrer(con)
    con.journal = []
    return con


# ---------------------------------------------------------------- the chain
class TestChaine(unittest.TestCase):
    def test_la_base_est_le_schema_de_0_3_2(self):
        self.assertEqual(hashlib.sha256(schema.MIGRATIONS[schema.BASE].encode()).hexdigest(), EMPREINTE_0_3_2)
        self.assertEqual((schema.BASE, schema.VERSION_0_3_2), (23, 1))

    def test_numerotation_continue_a_partir_de_la_base(self):
        self.assertEqual(sorted(schema.MIGRATIONS), list(range(schema.BASE, max(schema.MIGRATIONS) + 1)))

    def test_tables_reconnues_de_0_3_2(self):
        self.assertEqual(set(schema.TABLES_0_3_2), set(TABLES) - TABLES_AJOUTEES_APRES_0_3_2)

    def test_base_neuve(self):
        con = Modele()
        depot.migrer(con)
        self.assertEqual(con.etat["version"], max(schema.MIGRATIONS))
        self.assertEqual(con.forme(), ATTENDU)

    def test_base_de_0_3_2_renumerotee_puis_migree(self):
        con = base_0_3_2()
        depot.migrer(con)
        self.assertEqual(con.etat["version"], max(schema.MIGRATIONS))
        self.assertEqual(con.forme(), ATTENDU)
        self.assertIn("PRAGMA user_version=%d" % schema.BASE, con.journal)
        base = Modele()
        for instr in schema.instructions(schema.MIGRATIONS[schema.BASE]):
            base.execute(instr)
        # tables only: a migration that makes a table again gives it the same index
        tables = {i for i in con.ddl() if i.upper().startswith("CREATE TABLE")}
        self.assertFalse(tables & set(base.journal), "0.3.2 schema replayed")

    def test_base_a_jour_ne_recoit_rien(self):
        con = base_a_jour()
        avant = copy.deepcopy(con.etat)
        depot.migrer(con)
        self.assertEqual(con.ddl(), [])
        self.assertEqual(con.etat, avant)

    def test_migration_42_adds_the_deferred_qualifications_once(self):
        con = base_a_jour()
        del con.etat["table"]["qualification_differee"], con.etat["sql"]["qualification_differee"]
        con.etat["index"] = {i: t for i, t in con.etat["index"].items() if t != "qualification_differee"}
        con.etat["version"] = 41
        depot.migrer(con)
        self.assertEqual(con.etat["version"], max(schema.MIGRATIONS))
        self.assertEqual(con.forme(), ATTENDU)
        con.etat["version"] = 41                                    # replayed: the table is there
        con.journal = []
        depot.migrer(con)
        self.assertEqual(con.ddl(), [])

    def test_migration_33_colonne_deja_nommee_ne_fait_rien(self):
        con = base_a_jour()
        con.etat["version"] = 32
        depot.migrer(con)
        self.assertEqual(con.etat["version"], max(schema.MIGRATIONS))
        self.assertEqual(con.ddl(), [])
        self.assertEqual(con.forme(), ATTENDU)

    def test_migration_33_renomme_une_ancienne_colonne_projet(self):
        con = base_a_jour()
        cols = con.etat["table"]["sujet"]
        cols[cols.index("projet_tracker")] = "projet_ancien"        # an older name of the column
        con.etat["version"] = 32
        depot.migrer(con)
        self.assertEqual(con.etat["version"], max(schema.MIGRATIONS))
        self.assertEqual(len([s for s in con.ddl() if " RENAME COLUMN " in s]), 1)
        self.assertEqual(con.forme(), ATTENDU)
        avant = copy.deepcopy(con.etat)
        con.etat["version"] = 32                                    # replayed: nothing left to rename
        con.journal = []
        depot.migrer(con)
        self.assertEqual((con.ddl(), con.etat["table"]), ([], avant["table"]))

    def test_ancienne_base_a_24_prend_les_noms_generiques_du_routage(self):
        con = base_a_jour()
        for table, prefixe, nom in schema.RENOMMAGES_ROUTAGE:
            cols = con.etat["table"][table]
            cols[cols.index(nom)] = prefixe + "ancien"
        con.etat["version"] = 24
        depot.migrer(con)
        self.assertEqual(con.etat["version"], max(schema.MIGRATIONS))
        self.assertEqual(con.forme(), ATTENDU)
        self.assertEqual(len([s for s in con.ddl() if " RENAME COLUMN " in s]), len(schema.RENOMMAGES_ROUTAGE))

    def test_bases_hors_chaine_refusees_intactes(self):
        anciennes = Modele(21)
        anciennes.etat["table"] = {t: list(c) for t, c in TABLES.items()}
        v1_etrangere = Modele(schema.VERSION_0_3_2)
        v1_etrangere.etat["table"] = {"personne": ["id"]}
        sans_version = Modele(0)
        sans_version.etat["table"] = {"autre": ["id"]}
        for con in (anciennes, v1_etrangere, sans_version):
            avant = copy.deepcopy(con.etat)
            with self.assertRaises(RuntimeError):
                depot.migrer(con)
            self.assertEqual(con.etat, avant)
            self.assertEqual(con.ddl(), [])


class TestReconnaitre(unittest.TestCase):
    def test_cas(self):
        t032 = set(schema.TABLES_0_3_2)
        for (version, tables), attendu in (
                ((0, set()), ("chaine", 0)),
                ((0, {"sqlite_sequence"}), ("chaine", 0)),
                ((0, {"personne"}), ("inconnue", 0)),
                ((1, t032), ("0.3.2", 23)),
                ((1, t032 | {"secret", "sqlite_sequence"}), ("0.3.2", 23)),
                ((1, t032 - {"espace"}), ("inconnue", 1)),
                ((21, set(TABLES)), ("inconnue", 21)),
                ((22, t032), ("inconnue", 22)),
                ((23, t032), ("chaine", 23)),
                ((25, set(TABLES)), ("chaine", 25)),
                ((26, set(TABLES)), ("chaine", 26)),
                ((27, set(TABLES)), ("chaine", 27)),
                ((28, set(TABLES)), ("chaine", 28)),
                ((29, set(TABLES)), ("chaine", 29)),
                ((30, set(TABLES)), ("chaine", 30)),
                ((31, set(TABLES)), ("chaine", 31)),
                ((32, set(TABLES)), ("chaine", 32)),
        ):
            self.assertEqual(schema.reconnaitre(version, tables), attendu, (version, len(tables)))

    def test_tables_creees(self):
        self.assertEqual(schema.tables_creees('CREATE TABLE a (x);\nCREATE TABLE IF NOT EXISTS "b" (y);\n'
                                              'CREATE VIRTUAL TABLE c USING fts5(z);\nCREATE INDEX i ON a (x);'),
                         {"a", "b", "c"})


class TestModele(unittest.TestCase):
    """The model refuses what it does not know, instead of passing a migration it cannot judge."""

    def test_instruction_inconnue(self):
        with self.assertRaises(AssertionError):
            Modele().execute("DROP TABLE personne")

    def test_colonnes_et_contraintes(self):
        self.assertEqual(colonnes("id INTEGER PRIMARY KEY, nom TEXT CHECK (nom IN ('a,b','c')),\n"
                                  '"cle" TEXT, UNIQUE (nom, cle), CHECK (id > 0)'), ["id", "nom", "cle"])


if __name__ == "__main__":
    unittest.main()

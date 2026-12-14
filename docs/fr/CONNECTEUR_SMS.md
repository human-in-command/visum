> 🇬🇧 [English version](../SMS_CONNECTOR.md)

# Connecteur SMS Gateway (`sms_gateway`)

> **Socle uniquement (bouchon).** La normalisation E.164 (`assistant/noyau/telephone.py`), le rattachement par numéro, le routage multi-comptes et le client REST partagé (`assistant/connecteurs/rest.py`) sont en place ; le transport complet arrive dans le lot suivant.

Connecte Visum à une passerelle **Android SMS Gateway** auto-hébergée en HTTP/HTTPS, en pure bibliothèque standard Python (`assistant/connecteurs/sms_gateway/`).

Mêmes garde-fous `preflight` (SHA-256), même parole du titulaire (`--approval`), mêmes mandats et styles. Texte brut uniquement (`TEXTE_BRUT = True`, `TEXTE_MAX = 1600`), images refusées, pas de création de groupe, et **l'envoi direct reste fermé tant que le titulaire ne pose pas `ENVOI=direct`**.

## Configuration

`~/.config/assistant/assistant.ini` :

```ini
[general]
default_country_code = 33

[espace.perso]
nom = Personnel
categorie = perso
actif = 1

[compte.sms-perso]
espace = perso
provider = sms_gateway
envoi_mode = brouillon
```

Enregistrer les identifiants dans le coffre SQLite (jamais dans `assistant.ini`) :

```bash
visum connection --settings --connector sms_gateway
```

Clés admises : `SMS_GATEWAY_URL`, `SMS_GATEWAY_USER`, `SMS_GATEWAY_PASSWORD`, `SMS_GATEWAY_PHONE`, `ENVOI`. `http://` n'est autorisé que vers loopback (`127.0.0.1`, `localhost`, `::1`), les réseaux privés RFC 1918, `100.64.0.0/10` et `*.ts.net` ; tout hôte public exige `https://`.

## Numéros & routage

Rattacher un numéro E.164 à une fiche existante :

```bash
visum person identity-add <person> --phone +33639980102
```

Pour un premier message 1-à-1, cibler explicitement le compte SMS avec `--account` :

```bash
visum preflight open --action message --recipient <person> --account sms-perso --topic general --commitment no
visum propose --person <person> --account sms-perso --text "Bonjour" --judgment no --reason "accord titulaire"
visum send --proposal ID --preflight PF-N
```

> 🇫🇷 [Version française](fr/CONNECTEUR_WHATSAPP.md)

# WhatsApp Connector (`whatsapp`)

> **Foundation only (stub).** Phone normalization (`assistant/noyau/telephone.py`), phone-based person matching, multi-account routing, and the shared REST client (`assistant/connecteurs/rest.py`) are in place; full WhatsApp transport ships separately.

Connects Visum to a self-hosted **WhatsApp** REST bridge over HTTP/HTTPS using only the Python standard library (`assistant/connecteurs/whatsapp/`).

Same SHA-256 Pre-Flight gate, same owner approval (`--approval`), same mandates and writing styles. Plain text only (`TEXTE_BRUT = True`, `TEXTE_MAX = 4096`), no inline images, no new group creation, and **direct sending stays closed until the owner sets `ENVOI=direct`**.

## Configuration

`~/.config/assistant/assistant.ini`:

```ini
[general]
default_country_code = 33

[espace.perso]
nom = Personal
categorie = perso
actif = 1

[compte.wa-perso]
espace = perso
provider = whatsapp
envoi_mode = brouillon
```

Store connector credentials in the SQLite vault (never in `assistant.ini`):

```bash
visum connection --settings --connector whatsapp
```

Accepted keys: `WHATSAPP_URL`, `WHATSAPP_USER`, `WHATSAPP_PASSWORD`, `WHATSAPP_DEVICE`, `WHATSAPP_PHONE`, `ENVOI`. Plain `http://` is allowed only for loopback (`127.0.0.1`, `localhost`, `::1`), RFC 1918 private networks, `100.64.0.0/10`, and `*.ts.net`; any public host requires `https://`.

## Phone Identities & Routing

Attach an E.164 phone number to an existing person (WhatsApp targets use a known `wa:` messaging identifier or derive `<digits>@s.whatsapp.net` from a unique phone number):

```bash
visum person identity-add <person> --phone +33639980102
```

When starting a 1-on-1 message, target the WhatsApp account explicitly with `--account`:

```bash
visum preflight open --action message --recipient <person> --account wa-perso --topic general --commitment no
visum propose --person <person> --account wa-perso --text "Hello" --judgment no --reason "owner check"
visum send --proposal ID --preflight PF-N
```

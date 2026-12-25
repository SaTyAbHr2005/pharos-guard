"""The part "test". Do not look at its errors, and do not adjust a detector to it.

It was written on 25 December 2026, after the detectors were changed for the last time. The part
"first" was the held-out part before. Its errors were read, so it is one of the seen parts now.
"""
# ruff: noqa: E501 - each line is a text

FIRST = "Kiran Owen Shreya Signe Mateusz Nadia Yuki Ines Devendra Harriet Zubair Larysa Amara Wei"
LAST = (
    "Krishnamurthy Pritchard Banerjee Solberg Wojcik Mansour Kobayashi Figueroa Rathore Lancaster"
    " Ansari Tkachenko Nwosu Huang"
)
COMPANY = ["Marlow Bicycles", "Saffron Lane Bakery", "Highfield Dairy"]

WITH = [
    ("letter", "Hello {name},\nyour appointment on Thursday is confirmed. If you are late, send a message to {phone} or write to {email}.\nRegards\n{company}\n"),
    ("letter", "To whom it may concern,\nthis is to certify that {name} has worked for us since 2019. Her provident fund and salary go to account number {account}.\n"),
    ("letter", "I am writing about my late father. The insured person was {name}, policy {id}. The money can be sent to {iban}.\n"),
    ("mail", "Hi all, here is the list for the trip:\n\nname, phone, voter id\n{name}, {phone}, {voter}\n{name}, {phone}, {voter}\n\nPlease check it.\n"),
    ("mail", "From: {email}\nTo: {email}\nSubject: lost wallet\n\nMy card {card} was in it, and my licence {licence} too. Please block it.\n"),
    ("form", "Applicant: {name}\nMobile No.: {phone}\nE-mail: {email}\nAadhaar: {aadhaar}\nPAN No: {pan}\n"),
    ("form", "Nominee details\nName: {name}\nID proof (voter ID): {voter}\nBank a/c: {account}\nIFSC: {ifsc}\n"),
    ("invoice", "BILL TO: {company}\nGST No. {gstin}\n\nPayment options\nUPI: {upi}\nBank transfer: a/c {account}, IFSC {ifsc}\n"),
    ("table", "Customer,Email,Card used\n{name},{email},{card}\n{name},{email},{card}\n"),
    ("table", "first_name;last_login;phone_number;pan_number\n{name};2026-11-02;{phone};{pan}\n{name};2026-11-09;{phone};{pan}\n"),
    ("json", '{{"employee": {{"full_name": "{name}", "work_email": "{email}", "bank": {{"account_number": "{account}", "ifsc": "{ifsc}"}}}}}}\n'),
    ("json", '{{"event": "payment", "payer_vpa": "{upi}", "gstin": "{gstin}", "mobile": "{phone}"}}\n'),
    ("settings", 'provider "shop" {{\n  username = "deploy"\n  password = "{password}"\n  api_token = "{key}"\n}}\n'),
    ("settings", "spring.datasource.password={password}\naws.accessKeyId={key}\n"),
    ("code", 'headers = {{"Authorization": "Bearer {key}"}}\nconn = psycopg.connect("postgresql://shop:{password}@db.example.com/shop")\n'),
    ("code", "docker login registry.example.com -u ci -p {password}\nexport REGISTRY_TOKEN={key}\n"),
    ("log", "{time} DEBUG otp sent to {phone}, fallback {email}\n{time} ERROR aadhaar {aadhaar} already registered\n"),
    ("chat", "hey can you check why {email} cannot log in? temp password is {password}\n"),
    ("chat", "ok so {name} called again about the refund, number is {phone}, and he wants it on card {card}\n"),
]  # fmt: skip

WITHOUT = [
    ("prose", "The bakery on Queen Street sold {number} cakes. {company} pays for the new oven in May.\n"),
    ("prose", "Flight {number} from Kuala Lumpur lands at nine. The booking code is on the ticket {id}.\n"),
    ("prose", "Medical secrets of the pharaohs is the title of the talk. It is restricted to {number} guests.\n"),
    ("prose", "The film was directed by {name?} and won {number} prizes. Buenos Aires hosts the next festival.\n"),
    ("prose", "Customers like the Golden Harvest bread most. Call it luck. Confidential talks with Red River Mills go on.\n"),
    ("code", "type Session struct {{\n\tToken    string `json:\"token\"`\n\tPassword string `json:\"-\"`\n\tExpires  time.Time\n}}\n"),
    ("code", "if (!user.password) return res.status(400).json({{ error: 'password missing' }});\nconst apiKey = config.get('apiKey');\n"),
    ("code", "ALTER TABLE customers ADD COLUMN phone varchar(20);\nUPDATE jobs SET card_id = {id} WHERE hash = '{hash}';\n"),
    ("code", "!function(){{var t=window.k,n={{key:t,secret:null}};n.token=n.token||t}}();\n"),
    ("log", "{time} kernel: device {hash} registered, minor {number}, serial {id}\n"),
    ("log", "{time} GET /v1/customers/{id}/cards 200 {number}ms trace={hash}\n"),
    ("settings", "[package]\nname = \"shop\"\nversion = \"0.{number}.1\"\nchecksum = \"{hash}\"\n"),
    ("settings", "env:\n  DB_PASSWORD: ${{{{ secrets.DB_PASSWORD }}}}\n  TOKEN_TTL: {number}\n  ACCOUNT_LIMIT: {id}\n"),
    ("docs", "Every customer has an account page. The phone number field is optional. Passwords have at least {number} characters.\n"),
    ("docs", "### Rate limits\n\nSend at most {number} requests with one API key. The secret is shown once. Contact sales@example.com.\n"),
]  # fmt: skip

MARKED = [
    "Confidential\nPrepared for the board of {company}\n\n{body}",
    "{body}\n\nPage {number} | {company} | Strictly private & confidential\n",
    "# Budget\n\n> Sensitivity: Restricted\n\n{body}",
    "{body}\n--\nThis presentation is confidential. Do not distribute.\n",
    "[INTERNAL ONLY]\n\n{body}",
    "Subject: numbers for May (CONFIDENTIAL)\n\n{body}",
    "Security classification: Secret\n{body}",
]  # fmt: skip

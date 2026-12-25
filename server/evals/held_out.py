"""The part "test". Do not look at its errors, and do not adjust a detector to it.

It was written on 25 December 2026, after the detectors were changed for the last time, and it was
measured once. When a detector changes later, write a new part and move this one away.
"""
# ruff: noqa: E501 - each line is a text

FIRST = "Aditi Callum Roshni Ingeborg Stanislav Hala Daichi Lucia Harish Winifred Tariq Daryna Ngozi Jun"
LAST = (
    "Venkataraman MacLeod Chatterjee Nygaard Zielinski Khoury Nakamura Villanueva Shekhawat"
    " Thornbury Mirza Shevchenko Adebayo Lin"
)
COMPANY = ["Pinecrest Stationery", "Blue Heron Ferries", "Old Quarry Roasters"]

WITH = [
    ("letter", "Dear Sir or Madam,\nI bought a kettle from you in June and it stopped working. Please pay the money back to my account {account} ({ifsc}).\nYours faithfully,\n{name}\n{phone}\n"),
    ("letter", "Discharge summary\n{name}, 54 years, was admitted with chest pain and went home after three days. Next visit in two weeks. The family can be reached on {phone}.\n"),
    ("letter", "We hereby offer you, {name}, the position of store manager. Your documents ({pan}, {aadhaar}) were checked on the first day.\n"),
    ("mail", "Thanks for the quick answer!\n\nBest,\n{name}\nHead of Sales, {company}\nM: {phone} | {email}\n"),
    ("mail", "FYI, {name} will be on leave from the 3rd. For anything urgent please contact {name} ({email}).\n"),
    ("form", "1. Name (as on passport): {name}\n2. Contact number: {phone}\n3. Voter card no.: {voter}\n4. Licence: {licence}\n"),
    ("form", "ACCOUNT OPENING FORM\nCustomer name  {name}\nUID  {aadhaar}\nPAN  {pan}\nE-mail id  {email}\n"),
    ("invoice", "Remit to: {company}\nIBAN {iban}\nReference: invoice {number}\n"),
    ("invoice", "Seller GSTIN/UIN: {gstin}\nBuyer GSTIN/UIN: {gstin}\nScan to pay or send to {upi}\nA/c No: {account}\nIFS Code: {ifsc}\n"),
    ("table", "ticket\treporter\tcontact\tstatus\n{number}\t{name}\t{email}\topen\n{number}\t{name}\t{email}\tclosed\n"),
    ("table", "| Driver | Licence no. | Phone |\n|---|---|---|\n| {name} | {licence} | {phone} |\n| {name} | {licence} | {phone} |\n"),
    ("table", "date,guest,card,nights\n2026-10-04,{name},{card},2\n2026-10-05,{name},{card},1\n"),
    ("json", '{{"id": {number}, "user": {{"name": "{name}", "phone": "{phone}"}}, "kyc": {{"aadhaar_number": "{aadhaar}", "pan_number": "{pan}", "voter_id": "{voter}"}}}}\n'),
    ("json", '{{"method": "card", "number": "{card}", "holder": "{name}", "receipt_email": "{email}"}}\n'),
    ("settings", "# production\nexport PGPASSWORD='{password}'\nexport GITHUB_TOKEN={key}\n"),
    ("settings", "<datasource>\n  <username>app</username>\n  <password>{password}</password>\n  <apiKey>{key}</apiKey>\n</datasource>\n"),
    ("settings", '{{"ConnectionStrings": {{"Main": "Server=db.example.com;Database=shop;User Id=app;Password={password};"}}, "Slack": {{"BotToken": "{key}"}}}}\n'),
    ("code", "INSERT INTO customers (name, email, phone) VALUES ('{name}', '{email}', '{phone}');\n"),
    ("code", "FROM python:3.11-slim\nENV API_KEY={key}\nRUN mysql -h db.example.com -u root -p{password} shop < schema.sql\n"),
    ("code", "s = requests.Session()\ns.auth = ('app', '{password}')\ns.headers['X-Api-Key'] = '{key}'\n"),
    ("log", "{time} notify: SMS to {phone} delivered\n{time} notify: refund to {upi} queued, copy to {email}\n"),
    ("log", "{time} WARN card declined pan={card} customer=\"{name}\"\n{time} WARN login failed user={email}\n"),
    ("chat", "[10:42] front desk: who takes the call with {name}?\n[10:43] back office: me. her number is {phone}\n[10:45] front desk: ok, gpay is {upi}\n"),
    ("chat", "reset done, new pw: {password}\npls change it after the first login\n"),
    ("chat", "my aadhar is {aadhaar} and dl is {licence}, can you fill in the form for me\n"),
]  # fmt: skip

WITHOUT = [
    ("prose", "The ferry of {company} leaves at noon and carries {number} cars. Bring a warm coat.\n"),
    ("prose", "Parcel {id} weighs {number} grams. The label shows the code {hash}, which the scanner could not read.\n"),
    ("prose", "Token gestures do not help, the critics say. The key to the museum is its garden, open since 1998.\n"),
    ("prose", "The Corner Bookshop in Paris sells {number} books a day. {name?} signs copies on Sunday.\n"),
    ("prose", "Please treat the draft with care, but nothing in it is secret. Internal walls will be painted white.\n"),
    ("prose", "Sales grew by {number} percent in New Delhi and Cape Town. The Green Valley Fund bought more shares.\n"),
    ("code", "fn login(user: &str, password: &str) -> Result<Token, Error> {{\n    let token = issue(user)?;\n    Ok(token)\n}}\n"),
    ("code", "@pytest.fixture\ndef api_key(monkeypatch):\n    monkeypatch.setenv(\"API_KEY\", \"dummy\")\n    return os.environ[\"API_KEY\"]\n"),
    ("code", "git checkout {hash}\nmake test JOBS={number}\nssh-keygen -t ed25519 -f ./key -N \"\"\n"),
    ("code", "<input type=\"password\" name=\"password\" placeholder=\"Your password\" autocomplete=\"current-password\">\n"),
    ("log", "{time} INFO [pool-{number}] batch {id} finished: {number} ok, 0 failed\n{time} INFO next cursor {id}\n"),
    ("log", "{time} auth: token expired for session {hash}\n{time} auth: password changed for user {number}\n"),
    ("settings", "[database]\nhost = localhost\npassword = ${{DB_PASSWORD}}\npool = {number}\n\n[cache]\nkey_prefix = shop:\n"),
    ("settings", "\"integrity\": \"sha256-{hash}\",\n\"engines\": {{\"node\": \">={number}\"}},\n\"license\": \"MIT\"\n"),
    ("table", "sku,ean,stock,updated\n{id},{id},{number},2026-11-30\n{id},{id},{number},2026-12-01\n"),
    ("docs", "Q: I forgot my password. What now?\nA: Choose \"Forgot password\" on the sign-in page. The mail arrives in {number} minutes.\n"),
    ("docs", "The `account` table stores one row for each customer. `card_last4` holds four digits, `phone` can be empty.\n"),
    ("docs", "Report a problem to security@example.com. Do not send passwords, tokens or card numbers by mail.\n"),
]  # fmt: skip

MARKED = [
    "COMPANY CONFIDENTIAL - DO NOT COPY\n\n{body}",
    "{body}\n\nThis e-mail and its attachments are confidential and meant only for the person they are addressed to.\n",
    "---\ntitle: Plan\nclassification: confidential\n---\n{body}",
    "{company} Internal\n\n{body}",
    "{body}\n(c) {company} 2026, proprietary and confidential\n",
    "TLP:RED\n\n{body}",
    "Draft - Not for circulation\n\n{body}",
    "CONFIDENTIALITY LEVEL: RESTRICTED\n\n{body}",
    "{body}\n\n{number}\nStrictly Confidential\n",
]  # fmt: skip

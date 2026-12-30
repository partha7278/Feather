# Google Drive

[← Back to the README](../README.md)

Drive has no buckets, no regions and no signed requests, so its destination form
asks for different things: a folder, and a Google account to write as. Archives
are filed into that folder, with each slash in the file name template becoming a
real Drive folder underneath it.

**A folder.** Paste its ID or the browser URL of the folder you are looking at —
both work. Left blank, archives go to the account's own My Drive. If the folder
lives in a shared drive, give the shared drive's ID too.

**An OAuth client** is the usual way in, and the only one that works with a
personal Google account, because it writes as a person and uses that person's
storage.

1. In the Google Cloud console, enable the **Google Drive API** for a project.
2. Create an OAuth client of type **Web application**, and register Feather's
   callback as an authorised redirect URI. The destination form prints the exact
   URI to paste; it is your panel's address plus
   `/destinations/gdrive/callback`. Set `FEATHER_BASE_URL` when Feather is
   behind a reverse proxy, so the URI it prints is the one Google will be
   handed.
3. Paste the client ID and secret into the destination and save it. The account
   is stored, but nothing can write to it yet.
4. Press **Connect Google Drive**. Google asks for offline access to Drive and
   sends you back; Feather keeps the refresh token, sealed like every other
   credential, and renews its own access from then on.

Disconnecting forgets that token. The account and its folder stay, so
reconnecting is one press, and archives already written are untouched.

**A service account** needs no browser, which suits an unattended VPS — but a
service account owns no Drive storage of its own. It can only write into a
**shared drive** that somebody has shared with the key's `client_email`, giving
it edit access; pointed at an ordinary folder it will upload nothing and report
a quota error. Paste the whole downloaded JSON key file into the destination.
With Workspace domain-wide delegation, the **Impersonate** field names the user
to act as.

Verification works as it does everywhere else: after the upload, Feather re-reads
the file and compares its size and SHA-256 — including the checksum Drive
computes itself, which is an end-to-end check of what actually landed.

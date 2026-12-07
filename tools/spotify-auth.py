#!/usr/bin/env python3
# One-time Spotify login (Authorization Code + PKCE, no client secret). Saves the refresh
# token for the board. Usage: python3 spotify-auth.py <client_id> <output.json>
# Then copy the file to the board as /etc/spotify.json (chmod 600) and delete the local copy.
# In the Spotify developer dashboard the app needs the redirect URI http://127.0.0.1:8888/callback
import base64, hashlib, http.server, json, os, secrets, sys, urllib.parse, urllib.request, webbrowser

CLIENT_ID, OUT = sys.argv[1], sys.argv[2]
REDIRECT = "http://127.0.0.1:8888/callback"
SCOPES = "user-read-currently-playing user-read-playback-state user-modify-playback-state user-library-read"

verifier = secrets.token_urlsafe(64)[:96]
challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
state = secrets.token_urlsafe(16)
url = "https://accounts.spotify.com/authorize?" + urllib.parse.urlencode({
    "client_id": CLIENT_ID, "response_type": "code", "redirect_uri": REDIRECT, "scope": SCOPES,
    "code_challenge_method": "S256", "code_challenge": challenge, "state": state})

class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_GET(self):
        q = urllib.parse.parse_qs(urllib.parse.urlparse(self.path).query)
        if q.get("state", [""])[0] != state or "code" not in q:
            self.send_response(400); self.end_headers(); self.wfile.write(b"Login failed"); return
        body = urllib.parse.urlencode({"grant_type": "authorization_code", "code": q["code"][0],
            "redirect_uri": REDIRECT, "client_id": CLIENT_ID, "code_verifier": verifier}).encode()
        tok = json.load(urllib.request.urlopen(urllib.request.Request("https://accounts.spotify.com/api/token", body,
            {"Content-Type": "application/x-www-form-urlencoded"})))
        fd = os.open(OUT, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
        os.write(fd, json.dumps({"client_id": CLIENT_ID, "refresh_token": tok["refresh_token"]}).encode()); os.close(fd)
        self.send_response(200); self.send_header("Content-Type", "text/html"); self.end_headers()
        self.wfile.write(b"<h2>Spotify connected. You can close this tab.</h2>")
        print("saved, scopes:", tok.get("scope", ""))
        raise SystemExit

print("Open this in a browser on this computer:\n" + url, flush=True)
webbrowser.open(url)
try:
    http.server.HTTPServer(("127.0.0.1", 8888), H).handle_request()
except SystemExit:
    pass

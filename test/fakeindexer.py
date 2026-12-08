import os
from http.server import BaseHTTPRequestHandler, HTTPServer

CAPS = b"""<?xml version="1.0" encoding="UTF-8"?>
<caps><server title="fake"/><limits max="100" default="50"/>
<searching><search available="yes" supportedParams="q"/><movie-search available="yes" supportedParams="q,imdbid"/></searching>
<categories><category id="2000" name="Movies"/><category id="5000" name="TV"/></categories></caps>"""

EMPTY = b"""<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed"><channel><title>fake</title></channel></rss>"""


class Handler(BaseHTTPRequestHandler):
    def do_GET(self) -> None:
        print("REQ", self.path, flush=True)
        body = CAPS if "t=caps" in self.path else EMPTY
        self.send_response(200)
        self.send_header("Content-Type", "application/xml")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, format: str, *args: object) -> None:
        return


HTTPServer((os.environ["BIND_ADDR"], 9117), Handler).serve_forever()

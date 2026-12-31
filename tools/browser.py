from playwright.sync_api import sync_playwright
import functools, threading, http.server, sys, tempfile, subprocess, json
from pathlib import Path


class Quiet(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *args):
        pass


def run(url, save=False):
    with sync_playwright() as pw:
        b = pw.chromium.launch(channel="chrome", headless=True)
        for w in [1280, 390, 320]:
            p = b.new_page(viewport={"width": w, "height": 910})
            errors = []
            p.on("pageerror", lambda e: errors.append(str(e)))
            p.set_default_timeout(10000)
            p.goto(url)
            p.locator(".result").first.wait_for()
            if save and w == 1280:
                p.screenshot(path="docs/demo.png", full_page=True)
            assert p.locator(".result").count() == 3
            assert p.inner_text("#labels").lower() == "index only"
            assert p.evaluate("document.documentElement.scrollWidth <= innerWidth")
            p.locator(".result").last.click()
            assert "mobile app" in p.inner_text("#location")
            p.select_option("#layer", "1")
            assert p.locator(".result").count() == 1
            p.fill("#filter", "xzy")
            assert p.is_visible("#empty") and not p.is_visible("#detail")
            p.get_by_role("button", name="loyaltyRate").click()
            assert p.locator(".result").count() == 2
            assert p.inner_text("#labels").lower() == "stash"
            p.get_by_role("button", name="retryAfterMs").click()
            assert p.locator(".result").count() == 5
            assert p.evaluate("document.documentElement.scrollWidth <= innerWidth")
            p.fill("#filter", "checkout")
            assert p.locator(".result").count() == 1
            assert not errors, errors
            print(w, "OK")
            p.close()
        b.close()


def offline(binary):
    with tempfile.TemporaryDirectory() as tmp:
        f = Path(tmp)
        subprocess.run(["git", "init", "-q", tmp], check=True)
        phrase = "</script><img src=x onerror=alert(1)>"
        (f / "index.js").write_text("private-demo-code\n" + phrase, encoding="utf8")
        html = f / "private.html"
        command = [
            str(Path(binary).resolve()),
            "-repo",
            tmp,
            "-html",
            str(html),
            "-json",
            phrase,
        ]
        result = json.loads(
            subprocess.check_output(command, text=True, encoding="utf8")
        )
        assert result["query"] == phrase
        assert "private-demo-code" not in html.read_text(encoding="utf8")
        with sync_playwright() as pw:
            b = pw.chromium.launch(channel="chrome", headless=True)
            page = b.new_page()
            errors = []
            page.on("pageerror", lambda err: errors.append(str(err)))
            page.on(
                "request",
                lambda req: (
                    errors.append(req.url) if req.url.startswith("http") else None
                ),
            )
            page.goto(html.as_uri())
            assert page.inner_text("#literal") == phrase
            assert page.inner_text("#labels").lower() == "disk only"
            assert not page.locator("img").count()
            assert not errors, errors
            b.close()
            print("Offline report has escaped content and made zero HTTP requests")


if __name__ == "__main__":
    if len(sys.argv) > 2:
        run(sys.argv[2])
    else:
        offline(sys.argv[1])
        server = http.server.ThreadingHTTPServer(
            ("127.0.0.1", 0), functools.partial(Quiet, directory="docs")
        )
        threading.Thread(target=server.serve_forever, daemon=True).start()
        run("http://127.0.0.1:%d/" % server.server_port, False)
        server.shutdown()

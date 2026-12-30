#!/usr/bin/env python3
"""Checks LiferCam against a real Home Assistant and Mosquitto, end to end.

It starts both in Docker (on their own network, published on 127.0.0.1 only),
sets Home Assistant up through its onboarding and config-flow endpoints, plays
a recording with a bird in it as a camera through MediaMTX, runs LiferCam on a
copy of a data folder, turns the link on through the Settings page and reads
back through Home Assistant's REST API. It also makes automations from the
alert blueprint and reads what they send over the WebSocket API, with a test
alert, real visits and a bird's sound. See README.md. Python 3, no packages.
"""

import argparse, json, os, re, secrets, shutil, socket, sqlite3, subprocess, sys, tempfile, time
import urllib.error, urllib.parse, urllib.request

sys.dont_write_bytecode = True
import alerts

HA_IMAGE = "ghcr.io/home-assistant/home-assistant:stable"
MQ_IMAGE = "eclipse-mosquitto:2"
NET, HA, MQ = "lifercam-hacheck", "lifercam-hacheck-ha", "lifercam-hacheck-mqtt"
HA_PORT, MQ_PORT, RTSP_PORT, PAGE_PORT = 18123, 18833, 18554, 8100
HA_URL = "http://127.0.0.1:%d" % HA_PORT
PAGE = "http://127.0.0.1:%d" % PAGE_PORT
CLIENT = HA_URL + "/"

checks, failures = 0, []


def say(*a):
    print(time.strftime("%H:%M:%S"), *a, flush=True)


def check(what, ok, detail=""):
    global checks
    checks += 1
    say("ok  " if ok else "FAIL", what, ("| " + str(detail)) if detail != "" else "")
    if not ok:
        failures.append(what)


def docker(*args, quiet=True):
    return subprocess.run(("docker",) + args, check=True, capture_output=quiet, text=True)


def request(url, data=None, headers=None, form=False, method=None):
    headers = dict(headers or {})
    body = None
    if data is not None:
        if form:
            body = urllib.parse.urlencode(data).encode()
            headers["Content-Type"] = "application/x-www-form-urlencoded"
        else:
            body = json.dumps(data).encode()
            headers["Content-Type"] = "application/json"

    class NoRedirect(urllib.request.HTTPRedirectHandler):
        def redirect_request(self, *a):
            return None

    req = urllib.request.Request(url, data=body, headers=headers, method=method)
    try:
        with urllib.request.build_opener(NoRedirect).open(req, timeout=30) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.read()


def wait(what, fn, timeout=90, every=1.0):
    """Returns fn()'s first true answer, or its last one after timeout."""
    end = time.time() + timeout
    while True:
        try:
            got = fn()
        except (OSError, ValueError, KeyError):
            got = None
        if got or time.time() > end:
            return got
        time.sleep(every)


class Home:
    token = None

    def auth(self):
        return {"Authorization": "Bearer " + self.token}

    def api(self, path, data=None, method=None):
        code, raw = request(HA_URL + path, data, self.auth(), method=method)
        if code >= 300:
            raise ValueError("%s: %d %s" % (path, code, raw[:200]))
        return json.loads(raw) if raw[:1] in (b"{", b"[") else raw

    def states(self):
        return {s["entity_id"]: s for s in self.api("/api/states")}

    def lifercam(self):
        return {k: v for k, v in self.states().items() if ".lifercam_" in k}

    def state(self, entity):
        return self.states().get(entity)

    def up(self):
        return wait("Home Assistant", lambda: request(HA_URL + "/manifest.json")[0] == 200, 240)

    def onboard(self):
        """Makes the first user and takes a token (onboarding, then the auth API)."""
        code, raw = request(HA_URL + "/api/onboarding/users", {
            "client_id": CLIENT, "name": "Check", "username": "check",
            "password": secrets.token_hex(12), "language": "en"})
        if code != 200:
            raise SystemExit("onboarding failed: %d %s" % (code, raw))
        code, raw = request(HA_URL + "/auth/token", {
            "grant_type": "authorization_code", "code": json.loads(raw)["auth_code"],
            "client_id": CLIENT}, form=True)
        self.refresh = json.loads(raw)["refresh_token"]
        self.token = json.loads(raw)["access_token"]
        self.api("/api/onboarding/core_config", {})
        self.api("/api/onboarding/analytics", {})
        self.api("/api/onboarding/integration", {"client_id": CLIENT, "redirect_uri": CLIENT + "?auth_callback=1"})

    def new_token(self):
        code, raw = request(HA_URL + "/auth/token", {
            "grant_type": "refresh_token", "refresh_token": self.refresh, "client_id": CLIENT}, form=True)
        self.token = json.loads(raw)["access_token"]

    def add_mqtt(self, user, password):
        flow = self.api("/api/config/config_entries/flow", {"handler": "mqtt"})
        done = self.api("/api/config/config_entries/flow/" + flow["flow_id"], {
            "broker": MQ, "port": 1883, "username": user, "password": password,
            "other_settings": {"set_client_cert": False, "set_ca_cert": "off"}})
        return done.get("type") == "create_entry"


def page(path, form=None, origin=True):
    headers = {"Origin": PAGE} if form is not None and origin else {}
    return request(PAGE + path, form, headers, form=True)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--lifercam", required=True, help="the built program")
    ap.add_argument("--data", required=True, help="a data folder; a COPY of it is used")
    ap.add_argument("--video", required=True, help="a recording with birds in it (h264 or hevc)")
    ap.add_argument("--from", dest="start", type=float, default=0, help="seconds into the recording where a bird is")
    ap.add_argument("--seconds", type=float, default=40, help="how much of it to play each round")
    ap.add_argument("--models", default=os.path.expanduser("~/lifercam/models"))
    ap.add_argument("--names", default=os.path.expanduser("~/lifercam/config/bird_names_v2026.json"))
    ap.add_argument("--mediamtx", default=os.path.expanduser("~/lifercam/tools/mtx/mediamtx"))
    ap.add_argument("--camera", default="bird", help="the camera's name, as in the data")
    ap.add_argument("--country", default="US")
    ap.add_argument("--state", default="US-OK")
    ap.add_argument("--work", default=None, help="a folder for this run (default: a new temporary one)")
    ap.add_argument("--sound", default=os.path.expanduser("~/lifercam/tmp/soundref/cut60.wav"),
                    help="a recording of a Carolina Wren, played as the camera's sound")
    ap.add_argument("--keep", action="store_true", help="leave the containers running")
    a = ap.parse_args()

    work = a.work or tempfile.mkdtemp(prefix="lifercam-hacheck-")
    os.makedirs(work, exist_ok=True)
    os.chmod(work, 0o755)
    data = os.path.join(work, "data")
    if os.path.exists(data):
        shutil.rmtree(data)
    shutil.copytree(a.data, data, ignore=shutil.ignore_patterns("ring", "homeassistant.json"))
    db = os.path.join(data, "lifercam.db")
    try:
        alerts.seed(db, "DELETE FROM heard")  # so that the first wren is the first ever
    except sqlite3.OperationalError:
        pass  # data from before LiferCam listened
    procs, logs = {}, {}

    def start(name, cmd):
        logs[name] = open(os.path.join(work, name + ".log"), "w")
        procs[name] = subprocess.Popen(cmd, stdout=logs[name], stderr=subprocess.STDOUT, cwd=work)

    def stop(name):
        p = procs.pop(name, None)
        if p:
            p.terminate()
            try:
                p.wait(20)
            except subprocess.TimeoutExpired:
                p.kill()

    def remove_containers():
        subprocess.run(["docker", "rm", "-f", HA, MQ], capture_output=True)
        subprocess.run(["docker", "network", "rm", NET], capture_output=True)

    home = Home()
    try:
        # A round: the bird, then 45 seconds of nothing, so its visit ends.
        clip = os.path.join(work, "round.mp4")
        subprocess.run(["ffmpeg", "-v", "error", "-y", "-ss", str(a.start), "-t", str(a.seconds), "-i", a.video,
                        "-f", "lavfi", "-t", "45", "-i", "color=c=gray:s=640x360:r=10",
                        "-i", a.sound,
                        "-filter_complex", "[0:v]scale=640:360,fps=10,setsar=1[a];[1:v]setsar=1[b];[a][b]concat=n=2:v=1[v];[2:a]apad[s]",
                        "-map", "[v]", "-map", "[s]", "-t", str(a.seconds + 45),
                        "-c:v", "libx264", "-preset", "veryfast", "-g", "20", "-pix_fmt", "yuv420p",
                        "-c:a", "aac", "-ar", "16000", "-ac", "1", clip], check=True)

        remove_containers()
        mq_user, mq_pass = "lifercam", secrets.token_hex(12)
        mqdir = os.path.join(work, "mosquitto")
        shutil.rmtree(mqdir, ignore_errors=True)  # an earlier run's files belong to the broker's user
        os.makedirs(mqdir, exist_ok=True)
        os.chmod(mqdir, 0o777)
        with open(os.path.join(mqdir, "mosquitto.conf"), "w") as f:
            f.write("listener 1883\nallow_anonymous false\npassword_file /w/passwords\n")
        docker("run", "--rm", "-v", mqdir + ":/w", MQ_IMAGE, "sh", "-c",
               "mosquitto_passwd -c -b /w/passwords %s %s && chmod 644 /w/passwords" % (mq_user, mq_pass))
        docker("network", "create", NET)
        docker("run", "-d", "--name", MQ, "--network", NET, "-p", "127.0.0.1:%d:1883" % MQ_PORT,
               "-v", mqdir + ":/w:ro", "-v", mqdir + "/mosquitto.conf:/mosquitto/config/mosquitto.conf:ro", MQ_IMAGE)
        docker("run", "-d", "--name", HA, "--network", NET, "-p", "127.0.0.1:%d:8123" % HA_PORT, HA_IMAGE)
        say("waiting for Home Assistant")
        if not home.up():
            raise SystemExit("Home Assistant did not come up")
        home.onboard()
        say("Home Assistant", home.api("/api/config")["version"])
        check("the MQTT integration is added by script", home.add_mqtt(mq_user, mq_pass))

        with open(os.path.join(work, "mediamtx.yml"), "w") as f:
            f.write("logLevel: warn\nrtsp: yes\nrtspTransports: [tcp]\nrtspAddress: 127.0.0.1:%d\n"
                    "rtmp: no\nhls: no\nwebrtc: no\nsrt: no\nmoq: no\napi: no\nmetrics: no\npprof: no\nplayback: no\npaths:\n  all_others:\n" % RTSP_PORT)
        start("mediamtx", [a.mediamtx, os.path.join(work, "mediamtx.yml")])
        wait("MediaMTX", lambda: socket.create_connection(("127.0.0.1", RTSP_PORT), 1), 20)
        url = "rtsp://127.0.0.1:%d/test" % RTSP_PORT
        play = ["ffmpeg", "-v", "error", "-re", "-stream_loop", "-1", "-i", clip, "-c", "copy",
                "-f", "rtsp", "-rtsp_transport", "tcp", url]
        start("camera", play)

        settings = os.path.join(work, "lifercam.json")
        with open(settings, "w") as f:
            json.dump({"data": data, "models": a.models, "names": a.names, "listen": "127.0.0.1:%d" % PAGE_PORT,
                       "country": a.country, "state": a.state, "cameras": [{"name": a.camera, "url": url}]}, f)
        os.chmod(settings, 0o600)
        start("lifercam", [a.lifercam, "-config", settings])
        check("LiferCam's page is up", wait("page", lambda: page("/settings")[0] == 200, 120))
        time.sleep(3)
        check("nothing reaches Home Assistant while the link is off", not home.lifercam())

        def documented():
            return [v for k, v in home.states().items()
                    if k.startswith("automation.") and str(v["attributes"].get("id", "")).startswith("hacheck")]

        # The two automations of docs/home-assistant.md, as written there.
        doc = open(os.path.join(os.path.dirname(__file__), "..", "..", "docs", "home-assistant.md")).read()
        blocks = re.findall(r"```yaml\n(.*?)```", doc, re.S)[:2]
        conf = os.path.join(work, "automations.yaml")
        with open(conf, "w") as f:
            for i, b in enumerate(blocks):
                if i == 1:  # any bird of the stream will do for the check
                    b = re.sub(r"\{\{ state_attr\('event.lifercam_bird_visit', 'common_name'\) == 'Northern Cardinal' \}\}",
                               "{{ state_attr('event.lifercam_bird_visit', 'common_name') is not none }}", b)
                f.write("- id: 'hacheck%d'\n" % i + "".join("  " + l + "\n" for l in b.splitlines()))
        docker("cp", conf, HA + ":/config/automations.yaml")
        home.api("/api/services/automation/reload", {})
        autos = wait("automations", lambda: (lambda s: s if len(s) == 2 else None)(documented()), 30) or []
        check("both example automations load", len(autos) == 2 and all(x["state"] == "on" for x in autos),
              [(x["entity_id"], x["state"]) for x in autos])

        # The alert blueprint, put where Home Assistant looks for it, and four
        # automations made from it through the API the automation editor uses.
        ws = alerts.Socket(HA_PORT, home.token)
        docker("exec", HA, "mkdir", "-p", "/config/blueprints/automation/lifercam")
        docker("cp", os.path.join(os.path.dirname(__file__), "..", "..", "docs", "blueprints", "lifercam_alert.yaml"),
               HA + ":/config/blueprints/automation/" + alerts.BLUEPRINT)
        listed = ws.command("blueprint/list", domain="automation").get(alerts.BLUEPRINT, {})
        check("Home Assistant reads the blueprint", listed.get("metadata", {}).get("name") == "LiferCam bird alert" and "error" not in listed,
              listed.get("error") or sorted(listed.get("metadata", {}).get("input", {})))
        for name, inputs in alerts.automations().items():
            home.api("/api/config/automation/config/blueprint%s" % name,
                     {"alias": "Alert " + name, "use_blueprint": {"path": alerts.BLUEPRINT, "input": inputs}})
        def made():
            got = {v["attributes"].get("friendly_name"): v["state"] for k, v in home.states().items() if k.startswith("automation.alert_")}
            return got if len(got) == 4 and set(got.values()) == {"on"} else None
        got = wait("blueprint automations", made, 30)
        check("four automations are made from the blueprint", got, got or sorted(home.states()))

        code, raw = page("/settings/homeassistant/testalert", {})
        check("a test alert with the link off is refused plainly", code == 400 and b"Home Assistant is turned off" in raw, code)
        form = {"host": "127.0.0.1", "port": str(MQ_PORT), "user": mq_user, "password": mq_pass,
                "prefix": "homeassistant", "pageurl": PAGE}
        code, raw = page("/settings/homeassistant/test", form)
        check("the Test button connects", code == 200 and b"Connected. The broker accepted this." in raw, code)
        code, raw = page("/settings/homeassistant/test", dict(form, password="wrong"))
        line = re.search(rb"The test failed: [^<]*", raw)
        check("a wrong password is said plainly", line is not None and b"password" in line.group(0),
              line.group(0).decode() if line else raw[:200])
        code, _ = page("/settings/homeassistant", dict(form, on="on"), origin=False)
        check("a post from elsewhere is refused", code == 403, code)
        code, _ = page("/settings/homeassistant", dict(form, on="on"))
        check("the link is turned on from the page", code == 303, code)

        fixed = ["sensor.lifercam_last_bird", "image.lifercam_last_bird_picture", "event.lifercam_bird_visit",
                 "sensor.lifercam_visits_today", "sensor.lifercam_species_today", "sensor.lifercam_species_on_the_list",
                 "binary_sensor.lifercam_%s_camera" % a.camera]
        got = wait("entities", lambda: (lambda s: s if all(e in s for e in fixed) else None)(home.lifercam()), 60) or home.lifercam()
        check("the device's entities are there", all(e in got for e in fixed), sorted(got))
        cam = "binary_sensor.lifercam_%s_camera" % a.camera
        check("the camera sensor is on", wait("cam", lambda: home.state(cam)["state"] == "on", 60), home.state(cam)["state"])
        for e in fixed:
            s = home.state(e)
            attrs = {k: v for k, v in s["attributes"].items() if k not in ("entity_picture", "access_token", "icon")}
            say("    ", e, "=", s["state"], json.dumps(attrs))
        listed = home.state("sensor.lifercam_species_on_the_list")["state"]
        check("the species on the list is the page's number", listed == str(len(page("/list.csv")[1].strip().splitlines()) - 1), listed)

        def picture():
            code, raw = request(HA_URL + "/api/image_proxy/image.lifercam_last_bird_picture", headers=home.auth())
            return code == 200 and raw[:2] == b"\xff\xd8" and len(raw)
        size = wait("picture", picture, 30)
        check("the picture entity serves a JPEG", size, "%s bytes" % size)
        for e in ("event.lifercam_bird_heard", "sensor.lifercam_last_heard", "sensor.lifercam_species_heard_today"):
            s = home.state(e)
            check(e + " is there", s is not None and s["state"] != "unavailable", s and s["state"])

        def of(title):
            return [n for n in ws.notes if n["title"] == title]

        code, _ = page("/settings/homeassistant/testalert", {}, origin=False)
        check("a test alert asked for from elsewhere is refused", code == 403, code)
        wait("connected", lambda: b"Connected since" in page("/settings")[1], 30)
        code, _ = page("/settings/homeassistant/testalert", {})
        check("the test alert button works", code == 303, code)
        check("the page says what it did", b"Sent one test event to Home Assistant" in page("/settings?done=hatest")[1])
        want = "Test alert from LiferCam: Test bird"
        got = wait("test alerts", lambda: all(any(n["message"] == want for n in of(t)) for t in "ABC"), 20)
        check("the automations ran for the test event", got, [(n["title"], n["message"], n["data"]) for n in ws.notes])
        time.sleep(2)
        check("the one that takes no test events did not", not [n for n in of("D") if n["message"] == want])
        a_pic = next((n["data"].get("image") for n in of("A") if n["message"] == want), None)
        check("the picture entity is attached", a_pic == "/api/image_proxy/image.lifercam_last_bird_picture", a_pic)
        b_pic = next((n["data"].get("image") for n in of("B") if n["message"] == want), "") or ""
        check("the page's picture is attached where asked", b_pic.startswith(PAGE + "/media/") and request(b_pic)[1][:2] == b"\xff\xd8", b_pic)
        page("/settings/homeassistant/testalert", {})
        check("a second test alerts again, quiet time or not", wait("again", lambda: len([n for n in of("A") if n["message"] == want]) == 2, 20))
        shown = [(x["title"], x["message"]) for x in ws.command("persistent_notification/get")]
        check("Home Assistant shows the notifications", ("A", want) in shown, shown[:8])
        ran = {v["attributes"]["friendly_name"]: v["attributes"].get("last_triggered") for k, v in home.states().items() if k.startswith("automation.alert_")}
        say("     last_triggered:", json.dumps(ran))

        say("waiting for a visit to close")
        # The test events above are not a visit.
        ev = wait("event", lambda: next(({"attributes": e} for e in ws.events
            if e["entity"] == alerts.VISIT and e["event_type"] != "test"), None), 300, 2)
        check("the event entity fires when a visit closes", ev is not None, ev and ev["attributes"])
        if not ev:
            raise SystemExit("no visit closed; see " + work + "/lifercam.log")
        species = ev["attributes"]["species_id"]
        check("a species not on the list fires new_species", ev["attributes"]["event_type"] == "new_species")
        trig = wait("trigger", lambda: any(v["attributes"].get("last_triggered") for v in documented()), 15)
        check("the new species automation ran", trig)
        last = home.state("sensor.lifercam_last_bird")
        check("Last bird is that visit", last["attributes"].get("species_id") == species and last["state"] == ev["attributes"]["common_name"],
              (last["state"], last["attributes"].get("when")))
        code, _ = request(last["attributes"]["visit_url"])
        check("the visit link opens", code == 200, code)

        # The owner's yes on the Check page.
        cards = sorted(set(re.findall(rb'name="species" value="(avibase-[0-9A-F]+)"', page("/check")[1])))
        others = [c.decode() for c in cards if c.decode() != species][:2]
        for sp in [species] + others:
            page("/check/yes", {"species": sp, "kind": "new", "next": "/check"})
        want = str(len(page("/list.csv")[1].strip().splitlines()) - 1)
        t0 = time.time()
        check("a yes reaches Home Assistant", wait("list", lambda: home.state("sensor.lifercam_species_on_the_list")["state"] == want, 90),
              "%s species after %.0f s" % (want, time.time() - t0))
        def species_sensors():
            return {k: v for k, v in home.lifercam().items() if "visits_7d" in v["attributes"]}
        sensors = wait("species", lambda: (lambda s: s if len(s) == int(want) else None)(species_sensors()), 60) or species_sensors()
        check("there is one sensor for each species on the list", len(sensors) == int(want), sorted(sensors))
        for k, v in sorted(sensors.items()):
            say("    ", k, "=", v["state"], json.dumps({x: y for x, y in v["attributes"].items() if x not in ("icon",)}))
        for e in ("sensor.lifercam_visits_today", "sensor.lifercam_species_today"):
            say("    ", e, "=", home.state(e)["state"])

        say("waiting for another visit")
        said = {species, *others}
        named = {v["attributes"].get("common_name") for v in sensors.values()}
        def visits():
            return [e for e in ws.events if e["entity"] == alerts.VISIT and e["event_type"] != "test"]
        def listed_one(e):
            return e["species_id"] in said or e["common_name"] in named
        def kind_fits(i, all_):
            e = all_[i]
            if listed_one(e):
                return e["event_type"] in ("visit", "back")
            # A species with no yes says new_species once a day, then visit.
            told = any(x["species_id"] == e["species_id"] and x["event_type"] == "new_species" for x in all_[:i])
            return e["event_type"] == ("visit" if told else "new_species")
        seen = len(visits())
        nxt = wait("event", lambda: visits()[seen:], 300, 2)
        check("the next visit's kind matches the list", nxt and kind_fits(seen, visits()),
              nxt and (nxt[0]["event_type"], nxt[0]["common_name"], listed_one(nxt[0])))
        plain = wait("listed", lambda: [e for e in visits()[seen:] if listed_one(e)], 300, 2)
        if plain:
            check("a visit of a listed species is a plain visit", plain[0]["event_type"] in ("visit", "back"),
                  (plain[0]["event_type"], plain[0]["common_name"]))
        else:
            say("     no listed species came again; the plain visit is not checked")

        # Sound: the wren, the sensors, and the quiet time.
        heard = wait("heard", lambda: [e for e in ws.events if e["entity"] == alerts.HEARD and e["common_name"] == "Carolina Wren"], 300, 2)
        check("the wren's sound fires Bird heard", heard, heard and {k: v for k, v in heard[0].items() if k not in ("earlier", "event_types", "icon")})
        if heard:
            wren = heard[0]["species_id"]
            runs = wait("runs", lambda: (lambda n: n if n >= 2 else None)(alerts.heard_rows(db, wren)), 240, 3)
            time.sleep(5)
            fired = [e for e in ws.events if e["entity"] == alerts.HEARD and e["species_id"] == wren]
            check("the wren is heard again and again, and fires once", runs and len(fired) == 1, "%s runs stored, %d events" % (runs, len(fired)))
            check("first heard is said", heard[0]["event_type"] == "first_heard" and 0.5 <= heard[0]["sure"] <= 1, (heard[0]["event_type"], heard[0]["sure"]))
            s = home.state("sensor.lifercam_last_heard")
            check("Last heard is the wren", s["state"] == "Carolina Wren" and s["attributes"].get("camera") == a.camera,
                  (s["state"], {k: v for k, v in s["attributes"].items() if k != "icon"}))
        # Two runs of a listed species, an hour and ten days ago.
        run = sqlite3.connect(db).execute("SELECT id FROM runs WHERE mode='live' ORDER BY started_ms DESC LIMIT 1").fetchone()[0]
        alerts.seed(db, "INSERT INTO heard (run, camera, species, start_ms, end_ms, p, windows) VALUES (?,?,?,?,?,0.9,3)",
                    [(run, a.camera, species, int((time.time() - ago) * 1000), int((time.time() - ago + 10) * 1000)) for ago in (3600, 10 * 86400)])
        def with_heard():
            got = [v for k, v in species_sensors().items() if v["attributes"].get("heard_30d") == 2]
            return got[0] if got else None
        got = wait("heard figures", with_heard, 90, 3)
        check("a species sensor says what was heard", got and got["attributes"]["heard_7d"] == 1 and got["attributes"]["last_heard"],
              got and {k: got["attributes"][k] for k in ("common_name", "heard_7d", "heard_30d", "last_heard", "visits_7d")})
        other = [v["attributes"] for k, v in species_sensors().items() if v["attributes"].get("heard_30d") == 0]
        check("a species not heard says none", other and other[0]["heard_7d"] == 0 and other[0]["last_heard"] is None,
              other and (other[0]["common_name"], other[0]["heard_7d"], other[0]["last_heard"]))
        n = home.state("sensor.lifercam_species_heard_today")["state"]
        check("Species heard today counts", int(n) >= 1, n)

        # What the blueprint's automations sent, against every event there was.
        time.sleep(5)
        check("the WebSocket stayed open the whole time", not ws.closed)
        events, notes = list(ws.events), list(ws.notes)
        say("     events:", json.dumps([(e["entity"].split("_")[-1], e["event_type"], e["common_name"]) for e in events]))
        want = alerts.expected(events)
        for t, about in (("A", "everything, quiet 30 minutes"), ("B", "every visit, no quiet time"),
                         ("C", "another camera: tests alone"), ("D", "the wren skipped, no tests")):
            got = [n["message"] for n in notes if n["title"] == t]
            check("automation %s (%s) sent what it should" % (t, about), got == want[t], "sent %s" % got if got == want[t] else "sent %s, want %s" % (got, want[t]))
        names = [e["common_name"] for e in events if e["event_type"] != "test"]
        check("the quiet time held back a repeat", len(names) > len(set(names)) and len(want["A"]) < len(events), "%d events, %d alerts from A" % (len(events), len(want["A"])))
        check("a sound alert has no picture", all(not n["data"] for n in notes if n["message"].startswith("Heard")),
              [n["data"] for n in notes if n["message"].startswith("Heard")][:4])
        check("every notify was the chosen action", {n["service"] for n in notes} == {"persistent_notification"}, {n["service"] for n in notes})

        today = re.findall(rb"\n", page("/day.csv?day=" + time.strftime("%Y-%m-%d"))[1])
        say("     today's file has", len(today) - 1, "visits; visits today =", home.state("sensor.lifercam_visits_today")["state"])

        # A species leaves the list.
        before = set(species_sensors())
        leaver = others[0] if others else species
        page("/list/undo", {"species": leaver, "next": "/list"})
        t0 = time.time()
        gone = wait("gone", lambda: before - set(species_sensors()), 90)
        check("a species that leaves the list loses its sensor", gone and len(gone) == 1 and not (gone & set(home.states())),
              "%s after %.0f s" % (sorted(gone or []), time.time() - t0))

        # The camera stops.
        stop("camera")
        check("a stopped camera turns its sensor off", wait("off", lambda: home.state(cam)["state"] == "off", 90), home.state(cam)["state"])
        start("camera", play)

        def restored():
            s = home.lifercam()
            n = int(s["sensor.lifercam_species_on_the_list"]["state"])
            ok = all(e in s and s[e]["state"] != "unavailable" for e in fixed)
            return s if ok and len([1 for v in s.values() if "visits_7d" in v["attributes"]]) == n else None

        say("restarting Home Assistant")
        docker("restart", HA)
        home.up()
        time.sleep(5)
        home.new_token()
        back = wait("back", restored, 120)
        check("everything comes back after Home Assistant restarts", back, sorted((k, v["state"]) for k, v in (back or home.lifercam()).items()))
        size = wait("picture", picture, 30)
        check("the picture is back too", size, "%s bytes" % size)

        say("a species leaves while Home Assistant is stopped")
        before = set(species_sensors())
        docker("stop", HA)
        page("/list/undo", {"species": species, "next": "/list"})
        time.sleep(75)
        docker("start", HA)
        home.up()
        time.sleep(5)
        home.new_token()
        wait("settled", restored, 120)
        left = wait("left", lambda: (lambda gone: gone if gone and not (gone & set(home.states())) else None)(before - set(species_sensors())), 90)
        check("it is gone when Home Assistant is back", left, sorted(left or before))

        # Read now: the broker going away next is meant to be complained about.
        errs = docker("logs", HA).stdout + docker("logs", HA).stderr
        bad = [l for l in errs.splitlines() if "mqtt" in l.lower() and ("ERROR" in l or "WARNING" in l)]
        check("Home Assistant logged nothing wrong about MQTT", not bad, bad[:8])
        about = [l for l in errs.splitlines() if "blueprint" in l.lower()]
        for l in about[:12]:
            say("     log:", l)
        bad = [l for l in errs.splitlines() if ("ERROR" in l or "WARNING" in l)
               and any(w in l.lower() for w in ("blueprint", "automation", "template", "alert "))]
        check("Home Assistant logged nothing wrong about the blueprint or its automations", not bad, bad[:8])
        say("     lines that mention a blueprint:", len(about))

        say("restarting the broker")
        docker("restart", MQ)
        check("everything comes back after the broker restarts", wait("broker", restored, 180))
        got = made()
        check("the blueprint's automations are still on", got, got)
        docker("stop", MQ)
        wait("lost", lambda: b"Not connected:" in page("/settings")[1], 60)
        code, raw = page("/settings/homeassistant/testalert", {})
        check("a test alert with no broker is refused plainly", code == 400 and b"not connected to the broker" in raw, code)
        docker("start", MQ)
        check("and it connects again", wait("broker", restored, 180))

        page("/settings/homeassistant", dict(form, password=""))
        check("turning the link off makes the entities unavailable",
              wait("unavailable", lambda: all(v["state"] == "unavailable" for k, v in home.lifercam().items()), 30))

        stop("lifercam")
        text = open(os.path.join(work, "lifercam.log")).read()
        check("the password is not in LiferCam's log", mq_pass not in text)
        for l in text.splitlines():
            if "Home Assistant" in l:
                say("     log:", l.split("level=", 1)[-1])
    finally:
        for name in list(procs)[::-1]:
            stop(name)
        if not a.keep:
            remove_containers()
    say("%d checks, %d failed: %s" % (checks, len(failures), failures))
    say("logs and the copy of the data are in", work)
    sys.exit(1 if failures else 0)


if __name__ == "__main__":
    main()

"""The parts of hacheck.py for alerts: Home Assistant's WebSocket API and what
the automations made from docs/blueprints/lifercam_alert.yaml must have sent.
Python 3, no packages."""

import base64, json, os, socket, sqlite3, struct, threading, time

VISIT, HEARD = "event.lifercam_bird_visit", "event.lifercam_bird_heard"
BLUEPRINT = "lifercam/lifercam_alert.yaml"
QUIET = 30  # minutes, automation A's


class Socket:
    """Home Assistant's WebSocket API, as much as is needed: commands, and the
    notify actions and event entity changes as they happen."""

    def __init__(self, port, token):
        self.sock = socket.create_connection(("127.0.0.1", port), 30)
        key = base64.b64encode(os.urandom(16)).decode()
        self.sock.sendall(("GET /api/websocket HTTP/1.1\r\nHost: 127.0.0.1:%d\r\nUpgrade: websocket\r\n"
                           "Connection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n"
                           % (port, key)).encode())
        self.file = self.sock.makefile("rb")
        self.sending = threading.Lock()
        while self.file.readline() not in (b"\r\n", b""):
            pass
        self.sock.settimeout(None)
        self.read()  # auth_required
        self.write({"type": "auth", "access_token": token})
        if self.read()["type"] != "auth_ok":
            raise SystemExit("the WebSocket sign-in failed")
        self.lock = threading.Lock()
        self.results, self.notes, self.events, self.n = {}, [], [], 0
        self.closed = False
        threading.Thread(target=self.listen, daemon=True).start()
        for kind in ("call_service", "state_changed"):
            self.command("subscribe_events", event_type=kind)

    def write(self, message):
        self.frame(1, json.dumps(message).encode())

    def frame(self, opcode, data):
        head = bytes([0x80 | opcode])
        if len(data) < 126:
            head += bytes([0x80 | len(data)])
        else:
            head += bytes([0x80 | 126]) + struct.pack(">H", len(data))
        mask = os.urandom(4)
        with self.sending:
            self.sock.sendall(head + mask + bytes(b ^ mask[i % 4] for i, b in enumerate(data)))

    def read(self):
        whole = b""
        while True:
            first, second = self.file.read(2)
            n = second & 0x7F
            if n == 126:
                n = struct.unpack(">H", self.file.read(2))[0]
            elif n == 127:
                n = struct.unpack(">Q", self.file.read(8))[0]
            data = self.file.read(n)
            if first & 0x0F == 8:
                raise OSError("closed")
            if first & 0x0F > 8:  # a ping must be answered, or Home Assistant hangs up
                if first & 0x0F == 9:
                    self.frame(10, data)
                continue
            whole += data
            if first & 0x80:
                return json.loads(whole)

    def listen(self):
        try:
            while True:
                m = self.read()
                if m["type"] == "result":
                    self.results[m["id"]] = m
                elif m["type"] == "event":
                    self.take(m["event"])
        except (OSError, ValueError):
            self.closed = True  # Home Assistant went away

    def take(self, event):
        d = event["data"]
        if event["event_type"] == "call_service":
            if d["domain"] == "notify":
                sent = d["service_data"]
                self.notes.append({"service": d["service"], "title": sent.get("title"),
                                   "message": sent.get("message"), "data": sent.get("data")})
        elif d["entity_id"] in (VISIT, HEARD):
            new, old = d.get("new_state"), d.get("old_state")
            # A change to or from unavailable is not an event.
            if new and new["state"] not in ("unavailable", "unknown") and (not old or old["state"] != new["state"]) \
                    and (not old or old["state"] != "unavailable"):
                self.events.append(dict(new["attributes"], entity=d["entity_id"]))

    def command(self, kind, **more):
        with self.lock:
            self.n += 1
            n = self.n
            self.write(dict(more, id=n, type=kind))
        end = time.time() + 30
        while n not in self.results:
            if time.time() > end:
                raise ValueError("no answer to " + kind)
            time.sleep(0.05)
        r = self.results.pop(n)
        if not r["success"]:
            raise ValueError("%s: %s" % (kind, r.get("error")))
        return r.get("result")


def automations():
    """The four automations made from the blueprint. Their titles tell their
    notifications apart."""
    visit = {"visit_entity": VISIT, "picture_entity": ["image.lifercam_last_bird_picture"]}
    every = ["new_species", "back", "every_visit", "first_heard", "every_heard"]
    return {
        # Everything, both entities, the quiet time, the picture entity.
        "A": dict(visit, heard_entity=[HEARD], title="A", alert_on=every, quiet_minutes=QUIET),
        # Sightings alone, no heard entity, no quiet time, the page's picture.
        "B": dict(visit, title="B", alert_on=["every_visit"], quiet_minutes=0, picture="url"),
        # A camera that is not there: only test events.
        "C": dict(visit, heard_entity=[HEARD], title="C", alert_on=every, cameras=["no such camera"]),
        # The wren skipped, no test events.
        "D": dict(visit, heard_entity=[HEARD], title="D", alert_on=every, quiet_minutes=0,
                  skip=["carolina wren"], test_too=False, picture="none"),
    }


def message(e):
    """The words the blueprint must have said of an event."""
    name = e["common_name"]
    return {"test": "Test alert from LiferCam: " + name, "new_species": "New at your feeder: " + name,
            "back": "Back at your feeder: " + name, "first_heard": "Heard for the first time: " + name,
            "heard_back": "Heard again: " + name, "heard": "Heard: " + name,
            "visit": name + " at the feeder"}[e["event_type"]]


def expected(events):
    """What each automation must have sent for these events, in order."""
    want, said = {"A": [], "B": [], "C": [], "D": []}, set()
    for e in events:
        kind, name, text = e["event_type"], e["common_name"], message(e)
        if kind == "test":
            for k in "ABC":
                want[k].append(text)
            continue
        if name not in said:  # the whole check is shorter than A's quiet time
            want["A"].append(text)
            said.add(name)
        if e["entity"] == VISIT:
            want["B"].append(text)
        if name != "Carolina Wren":
            want["D"].append(text)
    return want


def seed(db, sql, rows=()):
    con = sqlite3.connect(db, timeout=30)
    with con:
        if rows:
            con.executemany(sql, rows)
        else:
            con.execute(sql)
    con.close()


def heard_rows(db, species_name_ids):
    con = sqlite3.connect(db, timeout=30)
    got = dict(con.execute("SELECT species, COUNT(*) FROM heard GROUP BY species").fetchall())
    con.close()
    return got.get(species_name_ids, 0)

"""What the table checks share: signed-in users, event streams read in a thread, and the checks
(expect, status, got, not_got) that count failures."""

import http.cookiejar
import json
import os
import queue
import threading
import time
import urllib.error
import urllib.parse
import urllib.request

PASSWORD = os.environ['TTRPG_PASSWORD']
failures = 0


class User:
    def __init__(self, name, base):
        self.name, self.base = name, base
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
        form = urllib.parse.urlencode({'username': name, 'password': PASSWORD}).encode()
        self.opener.open(urllib.request.Request(f'{base}/auth/session/token', data=form, method='POST',
                                                headers={'Content-Type': 'application/x-www-form-urlencoded'}), timeout=20)

    def call(self, method, path, body=None, headers=None):
        """(status, parsed body); headers: more request headers (Op-Id)"""
        data = json.dumps(body).encode() if body is not None else None
        req = urllib.request.Request(f'{self.base}{path}', data=data, method=method,
                                     headers={**({'Content-Type': 'application/json'} if data else {}), **(headers or {})})
        try:
            with self.opener.open(req, timeout=20) as res:
                return res.status, json.loads(res.read() or b'null')
        except urllib.error.HTTPError as e:
            raw = e.read()
            try:
                return e.code, json.loads(raw)
            except ValueError:
                return e.code, raw.decode()[:200]


class Stream:
    """An open event stream, read in a thread. Every event it got stays in .seen."""

    opened = []  # every stream, for the check that no player was ever sent a secret

    def __init__(self, user, cid, after=None, last_event_id=None, path=None, **query):
        """query: more of the stream's parameters (view_as, scene); path: another stream than the table's"""
        Stream.opened.append(self)
        self.user, self.q, self.seen, self.pending, self.text = user, queue.Queue(), [], [], []
        # a DM's player view is a player's stream: the check that no player was sent a secret reads it too
        self.as_player = 'view_as' in query
        params = {**({} if after is None else {'after': after}), **query}
        url = f'{user.base}{path or f"/vtt/campaigns/{cid}/events"}' + (f'?{urllib.parse.urlencode(params)}' if params else '')
        headers = {'Accept': 'text/event-stream'}
        if last_event_id is not None:
            headers['Last-Event-ID'] = str(last_event_id)
        self.res = user.opener.open(urllib.request.Request(url, headers=headers), timeout=60)
        self.headers = dict(self.res.headers)
        self.closed = threading.Event()
        threading.Thread(target=self._read, daemon=True).start()

    def _read(self):
        frame = {}
        try:
            for raw in self.res:
                line = raw.decode().rstrip('\r\n')
                self.text.append(line)
                if line == '':
                    if 'event' in frame:
                        frame['data'] = json.loads(frame.get('data', 'null'))
                        self.q.put(frame)
                    frame = {}
                elif not line.startswith(':'):
                    key, _, value = line.partition(':')
                    frame[key] = value[1:] if value.startswith(' ') else value
        except Exception:  # closed by us, or the server ended it
            pass
        self.closed.set()
        self.q.put(None)

    def _pull(self, timeout):
        try:
            e = self.q.get(timeout=timeout)
        except queue.Empty:
            return False
        if e is not None:
            self.seen.append(e)
            self.pending.append(e)
        return e is not None

    def next(self, match, timeout=5):
        """The first event (not taken yet) that matches, waiting up to timeout."""
        deadline = time.time() + timeout
        while True:
            for i, e in enumerate(self.pending):
                if match(e):
                    return self.pending.pop(i)
            left = deadline - time.time()
            if left <= 0 or (not self._pull(left) and self.closed.is_set() and self.q.empty()):
                return None

    def none(self, match, wait=0.6):
        """True when nothing matching arrives within wait."""
        return self.next(match, wait) is None

    def ended(self, timeout=5):
        return self.closed.wait(timeout)

    def close(self):
        try:
            self.res.close()
        except Exception:
            pass

    def everything(self):
        return '\n'.join(self.text)


def typed(t, **want):
    def match(e):
        if e.get('event') != t:
            return False
        payload = (e['data'] or {}).get('payload') or {}
        token = payload.get('token') or {}
        for key, value in want.items():
            have = payload.get(key, token.get(key, (e['data'] or {}).get(key)))
            if have != value:
                return False
        return True
    return match


def expect(label, got, want):
    global failures
    ok = got == want
    failures += 0 if ok else 1
    print(f'  {"ok  " if ok else "FAIL"} {label}: {got}{"" if ok else f" (want {want})"}')


def status(user, method, path, want, label, body=None, headers=None):
    code, out = user.call(method, path, body, headers)
    expect(f'{user.name} {label}', code, want)
    if code != want and isinstance(out, dict):
        print(f'        {out.get("detail")}')
    return out


def got(stream, label, match, timeout=5):
    e = stream.next(match, timeout)
    expect(f'{stream.user.name} is sent {label}', e is not None, True)
    return e


def not_got(stream, label, match, wait=0.6):
    expect(f'{stream.user.name} isn\'t sent {label}', stream.none(match, wait), True)

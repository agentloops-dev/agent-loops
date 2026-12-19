// A link to a server on the session's machine opens in that machine's browser (#8881), as on the
// Remote and the Mac (LoopbackLink.swift).
import { test } from "node:test";
import assert from "node:assert/strict";
import { load } from "./load.mjs";

globalThis.location = { hash: "", pathname: "/", search: "", hostname: "control.example.com" };
globalThis.addEventListener = () => {};
const { isLoopback, onSessionMachine, machineLink } = await load("src/model/loopbackLink.ts");
const { parseRoute, routeHash, takeOverURL } = await load("src/route.ts");

function fakeStore({ hosts = [{ id: "mac", machineID: "m1" }, { id: "server", machineID: "m2" }], plane = { machineID: "m1" } } = {}) {
  return {
    hosts: { value: hosts },
    plane: { value: plane },
    macHostID: { value: "mac" },
    agent: (_host, session) => (session === "s" ? { id: "s", cwd: "file:///w/a" } : undefined),
  };
}

test("a link to the machine's own server is loopback", () => {
  for (const href of ["http://localhost:3000", "https://localhost/", "http://LOCALHOST:8080/docs", "http://localhost./",
    "http://app.localhost:3000/a?b=c", "http://127.0.0.1:8080/docs", "http://127.1.2.3/", "http://127.255.255.255:1",
    "http://[::1]:3000/", "http://[0:0:0:0:0:0:0:1]/", "http://0.0.0.0:8000/"]) {
    assert.equal(isLoopback(href), true, href);
  }
});

test("every other link is not", () => {
  for (const href of ["https://example.com/", "http://localhost.example.com/", "http://notlocalhost:3000/", "http://128.0.0.1/",
    "http://127.0.0.256/", "http://10.0.0.1:3000/", "http://[::2]/", "http://192.168.1.127/", "ftp://localhost/",
    "file:///Users/a/localhost", "localhost:3000", "agents://agent/localhost", "mailto:a@localhost", ""]) {
    assert.equal(isLoopback(href), false, href);
  }
});

test("the page is on the session's machine only at localhost, for the machine that serves it", () => {
  const store = fakeStore();
  assert.equal(onSessionMachine(store, "mac", "localhost"), true);
  assert.equal(onSessionMachine(store, "mac", "127.0.0.1"), true);
  assert.equal(onSessionMachine(store, "server", "localhost"), false, "a server's session, read on the Mac");
  assert.equal(onSessionMachine(store, "mac", "control.example.com"), false, "the Mac's session, read on another computer");
  // No machine ids said: the person's Mac is the one that serves the page.
  const old = fakeStore({ hosts: [{ id: "mac" }, { id: "server" }], plane: null });
  assert.equal(onSessionMachine(old, "mac", "localhost"), true);
  assert.equal(onSessionMachine(old, "server", "localhost"), false);
});

test("a loopback link in a session opens its take-over tab at the address", () => {
  const store = fakeStore();
  const at = { host: "mac", folder: "file:///w/a", session: "s" };
  assert.deepEqual(machineLink(store, "http://localhost:3000/docs", at, "control.example.com"),
    { host: "mac", folder: "file:///w/a", session: "s", address: "http://localhost:3000/docs" });
  assert.deepEqual(machineLink(store, "http://localhost:3000/", { host: "server", session: "s" }, "localhost")?.folder, "file:///w/a",
    "the session's folder when the address names none");
  assert.equal(machineLink(store, "http://localhost:3000/", at, "localhost"), null, "on the session's machine: as now");
  assert.equal(machineLink(store, "https://example.com/", at, "control.example.com"), null, "every other link: as now");
  assert.equal(machineLink(store, "http://localhost:3000/", { nav: "work" }, "control.example.com"), null, "no session: as now");
});

test("the take-over tab's address carries the link once", () => {
  const url = takeOverURL("mac", "file:///w/a", "s", "browser", "http://localhost:3000/a?b=c");
  assert.equal(url, "/#/h/mac/p/file%3A%2F%2F%2Fw%2Fa/s/s/t/browser/u/http%3A%2F%2Flocalhost%3A3000%2Fa%3Fb%3Dc");
  assert.deepEqual(parseRoute(url.slice(1)),
    { host: "mac", folder: "file:///w/a", session: "s", takeOver: "browser", address: "http://localhost:3000/a?b=c" });
  assert.equal(routeHash({ host: "mac", folder: "x", session: "s", takeOver: "simulator", address: "http://localhost/" }),
    "#/h/mac/p/x/s/s/t/simulator", "a simulator goes nowhere");
  assert.equal(takeOverURL("mac", "x", "s", "browser"), "/#/h/mac/p/x/s/s/t/browser");
});

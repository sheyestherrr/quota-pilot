import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { IDDrawer } from "./components/IDDrawer";
import { setLang } from "./i18n";
import { initTheme, setTheme, useTheme } from "./theme";
import type { SeenID, SessionRow } from "./types";

const api = vi.hoisted(() => ({ request: vi.fn() }));
vi.mock("./api", async (original) => ({ ...(await original<object>()), request: api.request }));

const at = "2026-12-23T12:00:00Z";
const session = "3f2a9c1e-7b4d-4e21-9a6f-0c5d8e7b1a23";
const id = (type: string, state: SeenID["state"], client?: string, upstream?: string, places = ["request header X-Test-Id"]): SeenID => ({ type, state, client, upstream, places, at });
const row = { session: "92a63e3d92", provider: "claude", model: "claude-opus-5-6", account: "Work" } as SessionRow;

async function open(data: object) {
  api.request.mockResolvedValue(data);
  await act(async () => void render(<IDDrawer row={row} now={Date.parse(at)} onClose={() => {}} />));
}

beforeEach(() => setLang("en"));
afterEach(() => {
  cleanup();
  localStorage.clear();
  document.documentElement.removeAttribute("data-cpamp-plugin-host");
  document.documentElement.removeAttribute("data-theme");
});

describe("ID mapping of a session", () => {
  it("lists mapped, removed, and unmapped IDs for each account", async () => {
    const ids = [
      id("tool", "mapped", "toolu_client_2", "toolu_upstream_2", ["response content[].id"]),
      id("tool", "mapped", "toolu_client_1", "toolu_upstream_1", ["request content[].id"]),
      id("session", "mapped", session, "b81d04f7-1111-4222-9333-0c5d8e7b9c6e", ["request header X-Claude-Code-Session-Id", "request metadata.user_id.session_id"]),
      id("request", "removed", undefined, "req_1", ["response header Request-Id"]),
      { ...id("session", "text", session, session, ["request text"]), count: 3 },
      id("other", "unknown", "x", "x", ["request new_id"]),
      id("agent", "kept", "main", "main"),
    ];
    await open({ enabled: true, accounts: [{ auth_id: "b", at, ids }, { auth_id: "a", at, ids: [] }], labels: { a: "Alpha", b: "Beta" } });
    expect(api.request).toHaveBeenCalledWith("/sessions/ids?session=92a63e3d92");
    expect(screen.getByText(/^Beta/)).toBeTruthy();
    expect(screen.getByText(/^Alpha/)).toBeTruthy();

    const mapped = within(screen.getByRole("region", { name: "Mapped" }));
    expect(mapped.getAllByRole("row")[1].textContent).toContain("Sessionissued by the client3f2a9c1e-7b4…1a23b81d04f7-111…9c6e");
    expect(mapped.queryByText("toolu_client_1")).toBeNull();
    fireEvent.click(mapped.getByRole("button", { name: "Show 1 more: Tool call" }));
    expect(mapped.getByText("toolu_client_1")).toBeTruthy();
    expect(screen.getByRole("region", { name: "Removed from the response" }).textContent).toContain("Removedreq_1");
    const rest = screen.getByRole("region", { name: "Not mapped" }).textContent;
    for (const text of ["3 places in the conversation", "Unknown field", "Request body new_id", "Too short or unusual characters"]) expect(rest).toContain(text);

    expect(screen.queryByText(session)).toBeNull();
    fireEvent.click(screen.getByRole("switch", { name: "Show complete IDs" }));
    expect(screen.getAllByText(session)).toHaveLength(2);
  });

  it("explains why nothing is listed", async () => {
    await open({ enabled: false, accounts: [], labels: null });
    expect(screen.getByText("ID mapping is off")).toBeTruthy();
    cleanup();
    await open({ enabled: true, accounts: [], labels: {} });
    expect(screen.getByText("No IDs recorded")).toBeTruthy();
  });
});

describe("theme", () => {
  const root = document.documentElement;
  const Probe = () => {
    const { theme, hosted } = useTheme();
    return <output>{`${theme} ${hosted}`}</output>;
  };

  it("is the one chosen here, then the panel's, then dark", () => {
    initTheme();
    expect(root.dataset.theme).toBe("dark");
    localStorage.setItem("cli-proxy-theme", JSON.stringify({ state: { theme: "auto", resolvedTheme: "light" } }));
    initTheme();
    expect(root.dataset.theme).toBe("light");
    setTheme("dark");
    initTheme();
    expect(root.dataset.theme).toBe("dark");
    localStorage.clear();
    localStorage.setItem("cli-proxy-theme", "not JSON");
    initTheme();
    expect(root.dataset.theme).toBe("dark");
  });

  it("follows CPAMP inside its panel", async () => {
    initTheme();
    render(<Probe />);
    expect(screen.getByRole("status").textContent).toBe("dark false");
    await act(async () => {
      root.setAttribute("data-cpamp-plugin-host", "true");
      root.setAttribute("data-theme", "white");
    });
    expect(screen.getByRole("status").textContent).toBe("light true");
    setTheme("dark");
    initTheme();
    expect(root.dataset.theme).toBe("white");
    expect(localStorage.getItem("qr-theme")).toBeNull();
  });
});

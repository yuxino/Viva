import { describe, expect, it, vi } from "vitest";
import { initialWorkspaceState } from "../domain/workspace";
import { clearLastWorkspace, emptySession, loadSession, saveSession } from "./session";

function memoryStorage(initial?: string): Storage {
  let value = initial ?? null;
  return {
    getItem: vi.fn(() => value),
    setItem: vi.fn((_key: string, next: string) => {
      value = next;
    }),
    removeItem: vi.fn(),
    clear: vi.fn(),
    key: vi.fn(),
    get length() {
      return value ? 1 : 0;
    },
  };
}

describe("session persistence", () => {
  it("recovers safely from invalid data", () => {
    expect(loadSession(memoryStorage("not json"))).toEqual(emptySession);
  });

  it("starts with an empty session when the storage getter is blocked", () => {
    vi.spyOn(window, "localStorage", "get").mockImplementation(() => {
      throw new DOMException("Storage blocked", "SecurityError");
    });

    expect(loadSession()).toEqual(emptySession);
    expect(saveSession(initialWorkspaceState, emptySession)).toEqual(emptySession);
  });

  it("keeps session changes in memory when storage is full", () => {
    const storage = memoryStorage();
    vi.mocked(storage.setItem).mockImplementation(() => {
      throw new DOMException("Storage full", "QuotaExceededError");
    });
    const session = saveSession(
      {
        ...initialWorkspaceState,
        workspace: { rootPath: "/notes", name: "Notes", children: [] },
        viewMode: "preview",
      },
      emptySession,
      storage,
    );

    expect(session.lastWorkspacePath).toBe("/notes");
    expect(session.viewMode).toBe("preview");
    expect(clearLastWorkspace(session, storage)).toEqual({
      ...session,
      lastWorkspacePath: null,
    });
    expect(storage.setItem).toHaveBeenCalledTimes(2);
  });

  it("stores workspace metadata without document contents", () => {
    const storage = memoryStorage();
    const session = saveSession(
      {
        ...initialWorkspaceState,
        workspace: { rootPath: "/notes", name: "Notes", children: [] },
        documentOrder: ["private.md"],
        activeDocumentId: "private.md",
      },
      emptySession,
      storage,
    );

    expect(session.openDocuments).toEqual(["private.md"]);
    expect(storage.setItem).not.toHaveBeenCalledWith(
      expect.anything(),
      expect.stringContaining("document body"),
    );
  });
});

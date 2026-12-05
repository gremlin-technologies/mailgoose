import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { MenuButton } from "./menu";

// MG-146: the + menu near the bottom of the window opened below the button
// and ran off the screen, where nothing could scroll it into view.

const items = ["Send email", "Wait", "Add tag", "Remove tag", "If/else"].map((label) => ({ label, onSelect: () => {} }));

function at(top: number, menuHeight: number) {
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({
    top,
    bottom: top + 24,
    left: 400,
    right: 424,
    width: 24,
    height: 24,
    x: 400,
    y: top,
    toJSON: () => ({}),
  });
  vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(menuHeight);
}

async function openMenu() {
  render(
    <MenuButton label="Add a step" className="flow-add" items={items}>
      +
    </MenuButton>,
  );
  await userEvent.setup().click(screen.getByRole("button", { name: "Add a step" }));
  return screen.getByRole("menu", { name: "Add a step" });
}

describe("MenuButton placement", () => {
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  it("opens below the button when the menu fits", async () => {
    at(100, 300);
    expect((await openMenu()).style.top).toBe("128px");
  });

  it("opens above the button when the menu would run off the bottom", async () => {
    at(window.innerHeight - 40, 300);
    expect((await openMenu()).style.top).toBe(`${window.innerHeight - 40 - 4 - 300}px`);
  });

  it("stays inside the window when it fits neither below nor above", async () => {
    at(150, window.innerHeight - 40);
    expect((await openMenu()).style.top).toBe("32px");
  });
});

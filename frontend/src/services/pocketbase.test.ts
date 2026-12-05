// Who sees the edit button on a trail. It must mirror the trails update rule
// in the backend (trailsRules in backend/services/collection.go), which the
// backend access tests pin down.
import { describe, expect, it } from "vitest";
import type { MVTTrail, User } from "../types";
import { PocketBaseService } from "./pocketbase";

const user = (id: string, role: User["role"]): User => ({ id, email: `${id}@example.com`, role });
const trail = (owner: string, ridden: boolean) => ({ owner, ridden }) as MVTTrail;

describe("canEditTrail", () => {
  it.each([
    ["owner, ridden", user("u1", "Editor"), trail("u1", true), true],
    ["admin, someone else's ridden trail", user("a1", "Admin"), trail("u1", true), true],
    ["other editor, ridden trail", user("u2", "Editor"), trail("u1", true), false],
    ["other editor, unridden trail", user("u2", "Editor"), trail("u1", false), true],
    ["viewer, ridden trail", user("v1", "Viewer"), trail("u1", true), false],
    ["viewer, unridden trail", user("v1", "Viewer"), trail("u1", false), false],
    ["signed out", null, trail("u1", false), false],
  ])("%s", (_case, who, t, expected) => {
    expect(PocketBaseService.canEditTrail(t, who)).toBe(expected);
  });
});

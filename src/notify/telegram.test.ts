import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { extractReplyText } from "./telegram.js";

describe("extractReplyText", () => {
  const chatId = "555";
  it("returns the text of the latest message from the chat", () => {
    const updates = {
      result: [
        { update_id: 1, message: { chat: { id: 555 }, text: "ABCD" } },
        { update_id: 2, message: { chat: { id: 555 }, text: "WXYZ" } },
      ],
    };
    assert.equal(extractReplyText(updates, chatId), "WXYZ");
  });
  it("ignores messages from other chats", () => {
    const updates = { result: [{ update_id: 1, message: { chat: { id: 999 }, text: "nope" } }] };
    assert.equal(extractReplyText(updates, chatId), null);
  });
  it("returns null when there are no updates", () => {
    assert.equal(extractReplyText({ result: [] }, chatId), null);
  });
  it("trims whitespace from the reply text", () => {
    const updates = { result: [{ update_id: 1, message: { chat: { id: 555 }, text: "  AB12  " } }] };
    assert.equal(extractReplyText(updates, chatId), "AB12");
  });
});

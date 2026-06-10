import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { extractReplyText, escapeHtml } from "./telegram.js";

describe("extractReplyText", () => {
  const channelId = "555";

  it("returns the text of the latest message from the configured chat", () => {
    const updates = {
      result: [
        { update_id: 1, message: { chat: { id: 555 }, text: "ABCD" } },
        { update_id: 2, message: { chat: { id: 555 }, text: "WXYZ" } },
      ],
    };
    assert.equal(extractReplyText(updates, { channelId }), "WXYZ");
  });

  it("ignores messages from other chats", () => {
    const updates = { result: [{ update_id: 1, message: { chat: { id: 999 }, text: "nope" } }] };
    assert.equal(extractReplyText(updates, { channelId }), null);
  });

  it("returns null when there are no updates", () => {
    assert.equal(extractReplyText({ result: [] }, { channelId }), null);
  });

  it("trims whitespace from the reply text", () => {
    const updates = { result: [{ update_id: 1, message: { chat: { id: 555 }, text: "  AB12  " } }] };
    assert.equal(extractReplyText(updates, { channelId }), "AB12");
  });

  it("accepts an edited message too", () => {
    const updates = { result: [{ update_id: 1, edited_message: { chat: { id: 555 }, text: "ED99" } }] };
    assert.equal(extractReplyText(updates, { channelId }), "ED99");
  });

  // --- Channel-with-comments cases (real shapes captured from the live bot). ---
  // The configured chat is a CHANNEL; human replies land in its linked discussion
  // group, where the user comments ANONYMOUSLY (from = GroupAnonymousBot, is_bot
  // true) and Telegram also mirrors the channel post in as an auto-forward.
  const channel = "-1002437243104";
  const group = "-1003810419798";

  function anonComment(text: string) {
    return {
      update_id: 200,
      message: {
        message_id: 220,
        from: { id: 1087968824, is_bot: true, username: "GroupAnonymousBot" },
        sender_chat: { id: -1003810419798, type: "supergroup" },
        chat: { id: -1003810419798, type: "supergroup" },
        message_thread_id: 218,
        reply_to_message: { message_id: 218, is_automatic_forward: true },
        text,
      },
    };
  }

  const autoForward = {
    update_id: 199,
    message: {
      message_id: 218,
      from: { id: 777000, is_bot: false, first_name: "Telegram" },
      sender_chat: { id: -1002437243104, type: "channel" },
      chat: { id: -1003810419798, type: "supergroup" },
      is_automatic_forward: true,
      text: "🏟 REBOKS captcha — reply with the code",
    },
  };

  it("reads an anonymous comment in the linked discussion group", () => {
    const updates = { result: [autoForward, anonComment("ai2wL")] };
    assert.equal(extractReplyText(updates, { channelId: channel, linkedChatId: group }), "ai2wL");
  });

  it("ignores the auto-forwarded channel post mirrored into the group", () => {
    // Only the forward is present — must NOT be mistaken for a reply.
    const updates = { result: [autoForward] };
    assert.equal(extractReplyText(updates, { channelId: channel, linkedChatId: group }), null);
  });

  it("ignores the Telegram service account (777000) even with text", () => {
    const svc = {
      update_id: 5,
      message: { chat: { id: -1003810419798 }, from: { id: 777000 }, text: "service" },
    };
    assert.equal(extractReplyText({ result: [svc] }, { channelId: channel, linkedChatId: group }), null);
  });

  it("ignores anything posted AS the channel itself", () => {
    const echo = {
      update_id: 6,
      message: { chat: { id: -1003810419798 }, sender_chat: { id: -1002437243104 }, text: "echo" },
    };
    assert.equal(extractReplyText({ result: [echo] }, { channelId: channel, linkedChatId: group }), null);
  });

  it("ignores the bot's own messages", () => {
    const mine = {
      update_id: 7,
      message: { chat: { id: -1003810419798 }, from: { id: 42 }, text: "📥 Got captcha code" },
    };
    assert.equal(
      extractReplyText({ result: [mine] }, { channelId: channel, linkedChatId: group, botId: 42 }),
      null,
    );
  });

  it("does NOT read the group when no linkedChatId is configured (the original bug)", () => {
    const updates = { result: [anonComment("ai2wL")] };
    assert.equal(extractReplyText(updates, { channelId: channel }), null);
  });

  it("reads a reply posted INSIDE the channel (channel_post route)", () => {
    // A human reply typed in the channel arrives as channel_post at the channel
    // id, with no sender_chat and no from — must be accepted.
    const updates = {
      result: [
        { update_id: 9, channel_post: { chat: { id: -1002437243104, type: "channel" }, text: "Zx9Qa" } },
      ],
    };
    assert.equal(extractReplyText(updates, { channelId: channel, linkedChatId: group }), "Zx9Qa");
  });
});

describe("escapeHtml", () => {
  it("escapes &, <, >", () => {
    assert.equal(escapeHtml('a<b>&"c'), 'a&lt;b&gt;&amp;"c');
  });
});

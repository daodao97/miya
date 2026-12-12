// Pi exposes dialogs to extensions. Make them available to the model in
// interactive Miya sessions, including those using Pi's own provider.
export default function (pi: any) {
  // Session-only registration. Older Pi releases still support questions.
  const server = process.env.MIYA_PI_UI_SERVER;
  if (server && typeof pi.registerMcpServer === "function") {
    const { command, args } = JSON.parse(server);
    pi.registerMcpServer("miya", {
      command, args, timeout: 660, exposure: "hidden",
      toolExposure: { show_ui: "direct", update_ui: "direct", close_ui: "direct" },
    });
  }

  pi.registerTool({
    name: "miya_ask_question",
    label: "Ask a question",
    description: "Ask the user for a decision needed to continue. Provide distinct options for a single choice, or omit options for a written answer. Use the user's language.",
    parameters: {
      type: "object",
      properties: {
        question: { type: "string", minLength: 1 },
        options: { type: "array", items: { type: "string", minLength: 1 }, uniqueItems: true },
      },
      required: ["question"],
      additionalProperties: false,
    },
    async execute(_id: string, params: { question: string; options?: string[] }, signal: AbortSignal, _update: unknown, ctx: any) {
      const { question, options } = params;
      const answer = options?.length
        ? await ctx.ui.select(question, options, { signal })
        : await ctx.ui.input(question, undefined, { signal });
      return {
        content: [{ type: "text", text: answer ?? "The user skipped the question." }],
        details: { cancelled: answer === undefined },
      };
    },
  });
}

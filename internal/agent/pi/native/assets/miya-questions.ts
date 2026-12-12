// Pi exposes dialogs to extensions. Make them available to the model in
// interactive Miya sessions, including those using Pi's own provider.
export default function (pi: any) {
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

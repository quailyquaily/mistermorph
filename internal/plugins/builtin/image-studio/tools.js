export const tools = [
  {
    name: "image_generate",
    description:
      "Generates one image from a prompt and saves it to a local file under file_cache_dir or workspace_dir.",
    schema: {
      type: "object",
      properties: {
        prompt: {
          type: "string",
          description: "Image generation prompt.",
        },
        output_path: {
          type: "string",
          description:
            "Optional output path. Supports workspace_dir/... and file_cache_dir/... aliases. Relative paths resolve under file_cache_dir/images/. The final file extension is normalized to the returned PNG/JPEG MIME type.",
        },
      },
      required: ["prompt"],
    },
  },
  {
    name: "image_edit",
    description:
      "Edits one local image from a prompt and saves one output image under file_cache_dir or workspace_dir.",
    schema: {
      type: "object",
      properties: {
        prompt: {
          type: "string",
          description: "Image edit prompt.",
        },
        input_path: {
          type: "string",
          description: "Input image path. Supports workspace_dir/... and file_cache_dir/... aliases.",
        },
        use_active_image: {
          type: "boolean",
          description: "If true and input_path is empty, use the current session active image.",
        },
        output_path: {
          type: "string",
          description:
            "Optional output path. Supports workspace_dir/... and file_cache_dir/... aliases. Relative paths resolve under file_cache_dir/images/. The final file extension is normalized to the returned PNG/JPEG MIME type.",
        },
      },
      required: ["prompt"],
    },
  },
];

export async function execute(host, req) {
  const args = req?.args || {};
  switch (req?.name) {
    case "image_generate": {
      const res = await host.image.generate(args);
      return JSON.stringify(res, null, 2);
    }
    case "image_edit": {
      const res = await host.image.edit(args);
      return JSON.stringify(res, null, 2);
    }
    default:
      throw new Error(`Unknown image tool: ${req?.name}`);
  }
}

// Only a line naming Gray's authenticated image endpoint is an attachment.
// Keep the same spelling as ops.imageReference. Nothing else, including a
// remote Markdown image or another API path, ever becomes an image source.
const IMAGE =
  /^!\[([^[\]\r\n]*)\]\((\/api\/internal\/images\/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\)$/;

export type Attachment = { alt: string; src: string };

export function splitImages(value: string) {
  const images: Attachment[] = [];
  if (!value.includes("/api/internal/images/")) return { text: value, images };
  const lines = value.split("\n").filter((line) => {
    const match = IMAGE.exec(line);
    if (!match) return true;
    images.push({ alt: match[1], src: match[2] });
    return false;
  });
  return { text: lines.join("\n"), images };
}

export function withImages(text: string, images: Attachment[]): string {
  return [...(text ? [text] : []), ...images.map(({ alt, src }) => `![${alt}](${src})`)].join("\n");
}

export const ACCEPT = "image/png,image/jpeg,image/webp,image/gif";
const MAX_BYTES = 720 * 1024;

function encode(canvas: HTMLCanvasElement, type: string, quality?: number) {
  return new Promise<Blob>((resolve, reject) =>
    canvas.toBlob(
      (blob) => (blob ? resolve(blob) : reject(new Error("Image encoding failed"))),
      type,
      quality,
    ),
  );
}

// Decode locally and send pixels only: no EXIF location, embedded files
// or animation. Prefer lossless for screenshots, then reduce JPEG quality
// and finally dimensions until the base64 upload fits Gray's JSON limit.
export async function prepareImage(file: File): Promise<string> {
  const bitmap = await createImageBitmap(file);
  try {
    const canvas = document.createElement("canvas");
    const ctx = canvas.getContext("2d");
    if (!ctx) throw new Error("Canvas unavailable");
    const { width, height } = bitmap;
    const scale = Math.min(
      1,
      4096 / Math.max(width, height),
      Math.sqrt(7_999_999 / (width * height)),
    );
    for (let step = 0; step < 5; step++) {
      canvas.width = Math.max(1, Math.floor(width * scale * 0.75 ** step));
      canvas.height = Math.max(1, Math.floor(height * scale * 0.75 ** step));
      ctx.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
      if (step === 0 && file.type !== "image/jpeg") {
        const png = await encode(canvas, "image/png");
        if (png.size <= MAX_BYTES) return base64(png);
      }
      // JPEG needs a solid background behind transparent pixels.
      ctx.globalCompositeOperation = "destination-over";
      ctx.fillStyle = "white";
      ctx.fillRect(0, 0, canvas.width, canvas.height);
      for (const quality of step === 0 ? [0.92, 0.8] : [0.82]) {
        const jpeg = await encode(canvas, "image/jpeg", quality);
        if (jpeg.size <= MAX_BYTES) return base64(jpeg);
      }
    }
    throw new Error("Image is too large");
  } finally {
    bitmap.close();
  }
}

async function base64(blob: Blob) {
  const bytes = new Uint8Array(await blob.arrayBuffer());
  let binary = "";
  for (let i = 0; i < bytes.length; i += 8192)
    binary += String.fromCharCode(...bytes.subarray(i, i + 8192));
  return btoa(binary);
}

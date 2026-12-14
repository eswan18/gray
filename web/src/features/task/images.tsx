import { ImagePlus, X } from "lucide-react";
import {
  useLayoutEffect,
  useRef,
  useState,
  type ChangeEvent,
  type ClipboardEvent,
  type DragEvent,
} from "react";

import { isApiError } from "@/api/errors";
import { api } from "@/api/routes";
import { ACCEPT, prepareImage, splitImages, withImages, type Attachment } from "@/lib/images";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";

function Picture({ image, small = false }: { image: Attachment; small?: boolean }) {
  const [failed, setFailed] = useState(false);
  const name = image.alt || "Attachment";
  if (failed) return <span className="text-small text-muted">Image unavailable</span>;
  return (
    <a
      href={image.src}
      target="_blank"
      rel="noopener noreferrer"
      aria-label={`Open ${name} in a new tab`}
      className="block max-w-full cursor-zoom-in rounded-lg"
    >
      <img
        src={image.src}
        alt={name}
        loading="lazy"
        decoding="async"
        onError={() => setFailed(true)}
        className={cn(
          "rounded-lg border border-line bg-chip object-contain",
          small ? "size-20" : "max-h-80 max-w-full",
        )}
      />
    </a>
  );
}

export function Images({ images }: { images: Attachment[] }) {
  if (!images.length) return null;
  return (
    <div className="mt-1.5 flex flex-col items-start gap-2">
      {images.map((image, i) => (
        <Picture key={image.src + i} image={image} />
      ))}
    </div>
  );
}

const LIMIT = 8;

// One controlled value goes through the existing draft and save paths.
// A field shows the words in a textarea and the image lines as thumbnails.
// Read the latest value after every await, so typing during an upload stays.
export function useImages(
  value: string,
  change: (next: string) => void,
  field: string,
  phone: boolean,
  disabled = false,
) {
  const { text, images } = splitImages(value);
  const layout = phone ? "phone" : "desktop";
  const picker = useRef<HTMLInputElement>(null);
  const textarea = useRef<HTMLTextAreaElement>(null);
  const latest = useRef({ value, change });
  useLayoutEffect(() => {
    latest.current = { value, change };
  });
  const pending = useRef<{ controller: AbortController; files: File[] } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [dragging, setDragging] = useState(false);
  useLayoutEffect(() => () => pending.current?.controller.abort(), []);

  function cancel() {
    pending.current?.controller.abort();
    pending.current = null;
    setBusy(false);
    setError("");
    setDragging(false);
  }

  async function attach(files: File[]) {
    if (!files.length || disabled) return;
    textarea.current?.focus();
    if (files.length + images.length + (pending.current?.files.length ?? 0) > LIMIT)
      return setError("Attach up to 8 images at a time.");
    if (files.some((file) => !ACCEPT.split(",").includes(file.type)))
      return setError("Choose a PNG, JPEG, WebP or GIF image.");
    if (files.some((file) => file.size > 20 * 1024 * 1024))
      return setError("Choose an image up to 20 MiB.");
    setError("");
    // A second paste can arrive while the first screenshot is encoding.
    // The running loop picks it up without starting a parallel upload.
    if (pending.current) {
      pending.current.files.push(...files);
      return;
    }
    const upload = new AbortController();
    pending.current = { controller: upload, files };
    setBusy(true);
    const added: Attachment[] = [];
    try {
      for (const file of files) {
        const data = await prepareImage(file);
        upload.signal.throwIfAborted();
        const { id } = await api.uploadImage({ data }, upload.signal);
        upload.signal.throwIfAborted();
        const alt =
          Array.from(file.name.replace(/[[\]\r\n]/g, " ").trim())
            .slice(0, 100)
            .join("") || "Screenshot";
        added.push({ alt, src: `/api/internal/images/${id}` });
      }
    } catch (err) {
      if (!upload.signal.aborted)
        setError(
          isApiError(err) && err.kind === "validation"
            ? err.message
            : "Couldn't attach the image. Try again.",
        );
    } finally {
      if (!upload.signal.aborted) {
        if (added.length) {
          const current = splitImages(latest.current.value);
          latest.current.change(withImages(current.text, [...current.images, ...added]));
        }
        pending.current = null;
        setBusy(false);
      }
    }
  }

  const drop = {
    onDragOver(e: DragEvent) {
      if (!e.dataTransfer.types.includes("Files")) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = disabled ? "none" : "copy";
      setDragging(!disabled);
    },
    onDragLeave() {
      setDragging(false);
    },
    onDrop(e: DragEvent) {
      setDragging(false);
      if (!e.dataTransfer.files.length) return;
      e.preventDefault();
      void attach(Array.from(e.dataTransfer.files));
    },
  };
  const hint = `Attach image to ${field}`;
  return {
    busy,
    cancel,
    dragging,
    drop,
    input: {
      ref: textarea,
      value: text,
      onChange(e: ChangeEvent<HTMLTextAreaElement>) {
        change(withImages(e.target.value, images));
        setError("");
      },
      onPaste(e: ClipboardEvent<HTMLTextAreaElement>) {
        if (!e.clipboardData.files?.length) return;
        e.preventDefault();
        void attach(Array.from(e.clipboardData.files));
      },
    },
    button: (
      <>
        <input
          ref={picker}
          hidden
          type="file"
          multiple
          accept={ACCEPT}
          onChange={(e) => {
            void attach(Array.from(e.target.files ?? []));
            e.target.value = "";
          }}
        />
        <Button
          variant="icon"
          size={layout}
          aria-label={hint}
          title={`${hint} · Paste or drop a screenshot`}
          disabled={busy || disabled}
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => picker.current?.click()}
        >
          <ImagePlus aria-hidden="true" size={phone ? 19 : 16} />
        </Button>
      </>
    ),
    previews: (
      <>
        {images.length > 0 && (
          <div className="flex min-w-0 flex-wrap gap-2">
            {images.map((image, index) => (
              <div key={image.src + index} className="relative max-w-full">
                <Picture small image={image} />
                <Button
                  variant="icon"
                  size={layout}
                  aria-label={`Remove ${image.alt || "image"}`}
                  className="absolute -top-1 -right-1 border border-line bg-raised shadow-sm"
                  disabled={disabled}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => {
                    textarea.current?.focus();
                    setError("");
                    change(
                      withImages(
                        text,
                        images.filter((_, i) => i !== index),
                      ),
                    );
                  }}
                >
                  <X aria-hidden="true" size={15} />
                </Button>
              </div>
            ))}
          </div>
        )}
        {busy && (
          <span role="status" className="text-small text-muted">
            Uploading image…
          </span>
        )}
        {error && (
          <span role="alert" className="text-small text-warn">
            {error}
          </span>
        )}
      </>
    ),
  };
}

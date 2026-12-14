import * as Dialog from "@radix-ui/react-dialog";
import { ImagePlus, X } from "lucide-react";
import { useLayoutEffect, useRef, useState, type ChangeEvent, type ClipboardEvent } from "react";

import { isApiError } from "@/api/errors";
import { api } from "@/api/routes";
import { ACCEPT, prepareImage, splitImages, withImages, type Attachment } from "@/lib/images";
import { Button } from "@/ui/button";
import { cn } from "@/ui/cn";
import { scrim } from "@/ui/surface";

// Keep the dialog in the same React tree as the thumbnail so Radix
// restores focus to it, even inside a phone sheet or a draft.
function Picture({ image, small = false }: { image: Attachment; small?: boolean }) {
  const [failed, setFailed] = useState(false);
  const name = image.alt || "Attachment";
  if (failed) return <span className="text-small text-muted">Image unavailable</span>;
  return (
    <Dialog.Root>
      <Dialog.Trigger asChild>
        <Button
          variant="ghost"
          aria-label={`View ${name}`}
          className="min-h-11 min-w-11 max-w-full cursor-zoom-in rounded-lg p-0"
          // Safari can otherwise blur the editor to the page on a button press.
          onMouseDown={(event) => event.currentTarget.focus({ preventScroll: true })}
        >
          <img
            src={image.src}
            alt={name}
            draggable={false}
            loading="lazy"
            decoding="async"
            onError={() => setFailed(true)}
            className={cn(
              "rounded-lg border border-line bg-chip object-contain",
              small ? "size-20" : "max-h-80 max-w-full",
            )}
          />
        </Button>
      </Dialog.Trigger>
      <Dialog.Portal>
        <Dialog.Overlay
          onMouseDown={(e) => {
            if (e.target === e.currentTarget) e.preventDefault();
          }}
          className={cn(
            scrim,
            "z-50 flex overflow-auto overscroll-contain bg-scrim/80 px-4 py-[max(4rem,env(safe-area-inset-top))]",
          )}
        >
          <ImageViewer name={name} src={image.src} />
        </Dialog.Overlay>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

function ImageViewer({ name, src }: { name: string; src: string }) {
  const [full, setFull] = useState(false);
  const [canZoom, setCanZoom] = useState(false);
  const [failed, setFailed] = useState(false);
  // Keep the same image mounted through zooms and window resizes.
  const picture = useRef<HTMLImageElement>(null);
  useLayoutEffect(() => {
    const image = picture.current;
    if (!image || full) return;
    const observer = new ResizeObserver(() => {
      setCanZoom(
        image.naturalWidth > image.clientWidth || image.naturalHeight > image.clientHeight,
      );
    });
    observer.observe(image);
    return () => observer.disconnect();
  }, [full, failed]);
  return (
    <Dialog.Content
      data-image-viewer=""
      className="relative m-auto shrink-0 outline-none"
      aria-describedby={undefined}
      onKeyDown={(e) => e.stopPropagation()}
      onBlur={(e) => e.stopPropagation()}
    >
      <Dialog.Title className="sr-only">{name}</Dialog.Title>
      <Dialog.Close asChild>
        <Button
          variant="icon"
          size="phone"
          aria-label="Close image"
          className="fixed top-[max(0.75rem,env(safe-area-inset-top))] right-[max(0.75rem,env(safe-area-inset-right))] z-10 bg-raised text-fg shadow-sm"
        >
          <X size={20} aria-hidden="true" />
        </Button>
      </Dialog.Close>
      {failed ? (
        <p role="alert" className="rounded-lg bg-raised p-4 text-body">
          Image unavailable
        </p>
      ) : (
        <>
          <img
            ref={picture}
            src={src}
            alt={name}
            draggable={false}
            onError={() => setFailed(true)}
            className={cn(
              "rounded-lg bg-raised shadow-xl",
              full ? "max-w-none" : "max-h-[calc(100dvh-8rem)] max-w-[calc(100vw-2rem)]",
            )}
          />
          {canZoom && (
            <Button
              variant="ghost"
              aria-label={full ? "Fit image to screen" : "View at actual size"}
              className={cn(
                "absolute inset-0 min-h-0 rounded-lg p-0 hover:bg-transparent",
                full ? "cursor-zoom-out" : "cursor-zoom-in",
              )}
              onClick={() => setFull(!full)}
            />
          )}
        </>
      )}
    </Dialog.Content>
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
  useLayoutEffect(() => () => pending.current?.controller.abort(), []);

  function cancel() {
    pending.current?.controller.abort();
    pending.current = null;
    setBusy(false);
    setError("");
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

  const hint = `Attach image to ${field}`;
  return {
    busy,
    cancel,
    attach,
    error,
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

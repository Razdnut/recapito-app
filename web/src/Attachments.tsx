import { useRef, useState } from "react";
import type { Attachment } from "./api";

export function fileSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KiB`;
  return `${Math.round((bytes / 1024 / 1024) * 10) / 10} MiB`;
}

/** An image as a preview; selecting it opens it as large as the window allows. */
function Picture({ src, name }: { src: string; name: string }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [failed, setFailed] = useState(false);
  if (failed) return <p className="muted">The preview of {name} could not be loaded.</p>;
  return (
    <>
      <button type="button" className="picture" aria-label={`Enlarge ${name}`} title={`Enlarge ${name}`} onClick={() => dialog.current?.showModal()}>
        <img src={src} alt={name} loading="lazy" onError={() => setFailed(true)} />
      </button>
      {/* A click anywhere closes it, the backdrop included; Esc is the browser's own. */}
      <dialog ref={dialog} className="picture-large" aria-label={name} onClick={() => dialog.current?.close()}>
        <img src={src} alt={name} loading="lazy" />
        <button type="button" className="secondary">Close</button>
      </dialog>
    </>
  );
}

/**
 * Files the server keeps are shown or downloaded from it. A file the sender only
 * linked to is never loaded here: that would tell its host who reads the message.
 */
export function Attachments({ files }: { files: Attachment[] }) {
  return (
    <ul className="files" aria-label="Attachments">
      {files.map((f, i) => {
        if (f.url) {
          return (
            <li key={i}>
              {/^https?:\/\//i.test(f.url) ? (
                <a href={f.url} target="_blank" rel="noopener noreferrer">
                  Open {f.name}
                </a>
              ) : (
                f.name
              )}{" "}
              <span className="muted">not on this server: {f.url}</span>
            </li>
          );
        }
        const src = `/api/v1/attachments/${encodeURIComponent(f.id ?? "")}`;
        return (
          <li key={i}>
            {f.type?.startsWith("image/") && <Picture src={src} name={f.name} />}
            <a href={src} download={f.name}>
              Download {f.name}
            </a>{" "}
            <span className="muted">{fileSize(f.size ?? 0)}</span>
          </li>
        );
      })}
    </ul>
  );
}

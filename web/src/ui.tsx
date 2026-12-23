import { useEffect, useRef, useState } from "react";
import qrcode from "qrcode-generator";

export function errorText(e: unknown): string {
  return e instanceof Error ? e.message : "Something went wrong.";
}

export async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}

export function CopyButton({ text, label = "Copy" }: { text: string; label?: string }) {
  const [state, setState] = useState<"idle" | "done" | "failed">("idle");
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  async function onClick() {
    setState((await copyText(text)) ? "done" : "failed");
    clearTimeout(timer.current);
    timer.current = setTimeout(() => setState("idle"), 2000);
  }
  return (
    <button type="button" className="secondary" onClick={onClick}>
      {state === "done" ? "Copied" : state === "failed" ? "Copy failed: select the text" : label}
    </button>
  );
}

/** A value with its Copy button; the value is always rendered as text. */
export function CopyField({ label, value, secret }: { label: string; value: string; secret?: boolean }) {
  return (
    <div className={secret ? "field secret" : "field"}>
      <span className="field-label">{label}</span>
      <code className="field-value">{value}</code>
      <CopyButton text={value} label={`Copy ${label.toLowerCase()}`} />
    </div>
  );
}

export function CodeBlock({ label, code }: { label: string; code: string }) {
  return (
    <div className="codeblock">
      <div className="codeblock-head">
        <span>{label}</span>
        <CopyButton text={code} label="Copy example" />
      </div>
      <pre>{code}</pre>
    </div>
  );
}

export function QrCode({ payload }: { payload: string }) {
  const qr = qrcode(0, "M");
  qr.addData(payload);
  qr.make();
  const n = qr.getModuleCount();
  const quiet = 4;
  const cells: string[] = [];
  for (let y = 0; y < n; y++) {
    for (let x = 0; x < n; x++) {
      if (qr.isDark(y, x)) cells.push(`M${x + quiet} ${y + quiet}h1v1h-1z`);
    }
  }
  const size = n + quiet * 2;
  return (
    <svg
      className="qr"
      role="img"
      aria-label="QR code for pairing a phone"
      viewBox={`0 0 ${size} ${size}`}
      shapeRendering="crispEdges"
    >
      <rect width={size} height={size} fill="#fff" />
      <path d={cells.join("")} fill="#000" />
    </svg>
  );
}

/** The QR code at reading size; selecting it opens it as large as the window allows, for a phone held further away. */
export function QrZoom({ payload }: { payload: string }) {
  const dialog = useRef<HTMLDialogElement>(null);
  return (
    <>
      <button type="button" className="qr-open" aria-label="Enlarge the QR code" title="Enlarge the QR code" onClick={() => dialog.current?.showModal()}>
        <QrCode payload={payload} />
      </button>
      {/* A click anywhere closes it, the backdrop included; Esc is the browser's own. */}
      <dialog ref={dialog} className="qr-large" aria-label="Enlarged QR code" onClick={() => dialog.current?.close()}>
        <QrCode payload={payload} />
        <button type="button" className="secondary">Close</button>
      </dialog>
    </>
  );
}

export function when(iso?: string): string {
  if (!iso) return "never";
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? "unknown" : d.toLocaleString();
}

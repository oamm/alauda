import { X } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Toaster as Sonner, toast } from "sonner";
import { IconButton } from "./button";
import { semanticIcons } from "./status-indicator";

const durations = { success: 5000, info: 5000, warning: 8000, error: Infinity };
type Tone = keyof typeof durations;

function ToastContent({
  id,
  title,
  description,
  tone,
}: {
  id: string | number;
  title: string;
  description?: string;
  tone: Tone;
}) {
  const [hovered, setHovered] = useState(false);
  const [focused, setFocused] = useState(false);
  const remaining = useRef(durations[tone]);
  const paused = hovered || focused;
  const role = tone === "error" ? "danger" : tone === "info" ? "information" : tone;
  const Icon = semanticIcons[role];

  useEffect(() => {
    if (paused || remaining.current === Infinity) return;
    const started = performance.now();
    const timer = window.setTimeout(() => toast.dismiss(id), remaining.current);
    return () => {
      window.clearTimeout(timer);
      remaining.current = Math.max(
        0,
        remaining.current - (performance.now() - started),
      );
    };
  }, [id, paused]);

  return (
    <div
      className="alauda-toast-content"
      data-semantic-role={role}
      role={tone === "error" ? "alert" : undefined}
      onMouseEnter={() => setHovered(true)}
      onMouseLeave={() => setHovered(false)}
      onFocus={() => setFocused(true)}
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget))
          setFocused(false);
      }}
    >
      <Icon size={16} strokeWidth={1.75} aria-hidden="true" />
      <div>
        <strong>{title}</strong>
        {description ? <p>{description}</p> : null}
      </div>
      <IconButton
        label="Dismiss notification"
        variant="ghost"
        onClick={() => toast.dismiss(id)}
      >
        <X size={16} />
      </IconButton>
    </div>
  );
}

function notifyWithTone(tone: Tone, title: string, description?: string) {
  return toast.custom(
    (id) => (
      <ToastContent
        id={id}
        tone={tone}
        title={title}
        description={description}
      />
    ),
    { duration: Infinity },
  );
}

export const notify = {
  success: (title: string, description?: string) =>
    notifyWithTone("success", title, description),
  info: (title: string, description?: string) =>
    notifyWithTone("info", title, description),
  warning: (title: string, description?: string) =>
    notifyWithTone("warning", title, description),
  error: (title: string, description?: string) =>
    notifyWithTone("error", title, description),
};

export function Toaster() {
  return (
    <Sonner
      className="alauda-toast"
      position="top-right"
      visibleToasts={3}
      expand
      offset={{
        top: "calc(var(--topbar-height) + var(--space-4))",
        right: "var(--space-4)",
      }}
      mobileOffset={{
        top: "calc(var(--topbar-height) + var(--space-4))",
        right: "var(--space-4)",
        left: "var(--space-4)",
      }}
      style={{ "--width": "var(--toast-width)" } as React.CSSProperties}
    />
  );
}

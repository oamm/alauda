import { forwardRef, useEffect, useRef, type HTMLAttributes } from "react";
import { useOverlayScrollbars } from "overlayscrollbars-react";
import "overlayscrollbars/styles/overlayscrollbars.css";
import { cn } from "../../lib/utils";
import "./scroll-area.css";

type Axis = "vertical" | "horizontal" | "both" | "none";

export const ScrollArea = forwardRef<
  HTMLDivElement,
  HTMLAttributes<HTMLDivElement> & {
    axis?: Axis;
    viewportClassName?: string;
  }
>(function ScrollArea(
  { axis = "vertical", className, viewportClassName, children, ...props },
  ref,
) {
  const host = useRef<HTMLDivElement>(null);
  const viewport = useRef<HTMLDivElement | null>(null);
  const [initialize, instance] = useOverlayScrollbars({
    options: {
      overflow: {
        x: axis === "vertical" ? "hidden" : "scroll",
        y: axis === "horizontal" ? "hidden" : "scroll",
      },
      scrollbars: {
        theme: "os-theme-alauda",
        visibility: "auto",
        autoHide: "leave",
        autoHideDelay: 850,
      },
    },
  });

  useEffect(() => {
    if (
      axis === "none" ||
      !host.current ||
      !viewport.current ||
      typeof ResizeObserver === "undefined" ||
      window.matchMedia?.("(forced-colors: active)")?.matches
    )
      return;
    try {
      initialize({
        target: host.current,
        elements: { viewport: viewport.current },
        cancel: { nativeScrollbarsOverlaid: false },
      });
    } catch {
      // Keep the CSS overflow behavior if the scrollbar enhancement is unavailable.
      instance()?.destroy();
    }
    return () => instance()?.destroy();
  }, [axis, initialize, instance]);

  return (
    <div
      ref={host}
      className={cn("alauda-scroll-area", className)}
      data-scroll-axis={axis}
    >
      <div
        {...props}
        ref={(element) => {
          viewport.current = element;
          if (typeof ref === "function") ref(element);
          else if (ref) ref.current = element;
        }}
        className={cn("alauda-scroll-viewport", viewportClassName)}
      >
        {children}
      </div>
    </div>
  );
});

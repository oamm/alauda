export const dateLocale = "en-GB";

function dateFormatter(timeZone?: string, seconds = false) {
  return new Intl.DateTimeFormat(dateLocale, {
    day: "2-digit",
    month: "short",
    year: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    second: seconds ? "2-digit" : undefined,
    hourCycle: "h23",
    timeZone,
  });
}

const formatters = new Map<string, Intl.DateTimeFormat>();

export function formatDateTime(
  value: string,
  timeZone?: string,
  seconds = false,
) {
  const date = new Date(value);
  if (!Number.isFinite(date.getTime())) return "n/a";
  const key = `${timeZone ?? "local"}:${seconds}`;
  let format = formatters.get(key);
  if (!format) {
    format = dateFormatter(timeZone, seconds);
    formatters.set(key, format);
  }
  return format.format(date);
}

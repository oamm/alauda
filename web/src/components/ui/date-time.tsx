import { useState } from "react";
import type {
  CalendarDate,
  CalendarDateTime,
  DateValue,
  Time,
} from "@internationalized/date";
import {
  Button,
  Calendar,
  CalendarCell,
  CalendarGrid,
  CalendarGridBody,
  CalendarGridHeader,
  CalendarHeaderCell,
  CalendarMonthPicker,
  CalendarYearPicker,
  DateInput,
  DateSegment,
  DatePicker as AriaDatePicker,
  DateRangePicker as AriaDateRangePicker,
  Dialog,
  FieldError,
  Group,
  I18nProvider,
  Label,
  Popover,
  RangeCalendar,
  TimeField,
  type DatePickerProps,
  type DateRangePickerProps,
  type TimeFieldProps,
} from "react-aria-components";
import { CalendarDays, ChevronLeft, ChevronRight } from "lucide-react";
import { dateLocale } from "../../lib/date-format";
import { Select } from "./controls";
import "./date-time.css";

type FieldLabel = { label: string; compactLabel?: boolean };
const monthLabel = new Intl.DateTimeFormat(dateLocale, { month: "short", timeZone: "UTC" });

export function useTimeOverlayRoot() {
  const [root, setRoot] = useState<Element>();
  return [
    root,
    (element: HTMLElement | null) => {
      if (element)
        setRoot(element.closest("[data-time-overlay-root]") ?? undefined);
    },
  ] as const;
}

function DateSegments({ slot }: { slot?: "start" | "end" }) {
  return (
    <DateInput slot={slot} className="alauda-date-segments">
      {(segment) => {
        let text = segment.text;
        if (segment.type === "month") {
          text = segment.isPlaceholder || segment.value == null ? "MMM" : monthLabel.format(new Date(Date.UTC(2000, segment.value - 1, 1)));
        } else if (segment.type === "literal") {
          text = text.replace(/\//g, " ").replace(/\s+at\s+/, ", ");
        }
        return <DateSegment segment={segment}>{text}</DateSegment>;
      }}
    </DateInput>
  );
}

function CalendarContents() {
  return (
    <>
      <div className="alauda-calendar-heading">
        <Button
          slot="previous"
          className="alauda-calendar-button"
          aria-label="Previous month"
        >
          <ChevronLeft size={16} />
        </Button>
        <CalendarMonthPicker format="short">
          {({ items, value, onChange, "aria-label": label }) => (
            <Select
              aria-label={label}
              value={String(value)}
              onChange={(event) => onChange(Number(event.target.value))}
            >
              {items.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.formatted}
                </option>
              ))}
            </Select>
          )}
        </CalendarMonthPicker>
        <CalendarYearPicker>
          {({ items, value, onChange, "aria-label": label }) => (
            <Select
              aria-label={label}
              value={String(value)}
              onChange={(event) => onChange(Number(event.target.value))}
            >
              {items.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.formatted}
                </option>
              ))}
            </Select>
          )}
        </CalendarYearPicker>
        <Button
          slot="next"
          className="alauda-calendar-button"
          aria-label="Next month"
        >
          <ChevronRight size={16} />
        </Button>
      </div>
      <CalendarGrid weekdayStyle="short">
        <CalendarGridHeader>
          {(day) => <CalendarHeaderCell>{day}</CalendarHeaderCell>}
        </CalendarGridHeader>
        <CalendarGridBody>
          {(date) => <CalendarCell date={date} />}
        </CalendarGridBody>
      </CalendarGrid>
    </>
  );
}

function CalendarButton() {
  return (
    <Button className="alauda-date-trigger" aria-label="Open calendar">
      <CalendarDays size={16} aria-hidden="true" />
    </Button>
  );
}

function DateControl<T extends DateValue>({
  label,
  compactLabel,
  ...props
}: DatePickerProps<T> & FieldLabel) {
  const [portal, overlayRoot] = useTimeOverlayRoot();
  return (
    <I18nProvider locale={dateLocale}>
      <AriaDatePicker
        {...props}
        ref={overlayRoot}
        className="alauda-temporal-field"
      >
        <Label className={compactLabel ? "sr-only" : undefined}>{label}</Label>
        <Group className="alauda-temporal-control">
          <DateSegments />
          <CalendarButton />
        </Group>
        <FieldError className="alauda-temporal-error" />
        <Popover
          className="alauda-temporal-popover alauda-calendar-popover"
          offset={8}
          UNSTABLE_portalContainer={portal}
        >
          <Dialog>
            <Calendar className="alauda-calendar">
              <CalendarContents />
            </Calendar>
          </Dialog>
        </Popover>
      </AriaDatePicker>
    </I18nProvider>
  );
}

export function DatePicker(props: DatePickerProps<CalendarDate> & FieldLabel) {
  return <DateControl {...props} granularity="day" />;
}

export function DateTimePicker(
  props: DatePickerProps<CalendarDateTime> & FieldLabel,
) {
  return (
    <DateControl
      {...props}
      granularity={props.granularity ?? "minute"}
      hourCycle={24}
    />
  );
}

export function TimePicker({
  label,
  compactLabel,
  ...props
}: TimeFieldProps<Time> & FieldLabel) {
  return (
    <I18nProvider locale={dateLocale}>
      <TimeField {...props} hourCycle={24} className="alauda-temporal-field">
        <Label className={compactLabel ? "sr-only" : undefined}>{label}</Label>
        <Group className="alauda-temporal-control">
          <DateSegments />
        </Group>
        <FieldError className="alauda-temporal-error" />
      </TimeField>
    </I18nProvider>
  );
}

export function DateRangePicker({
  label,
  compactLabel,
  ...props
}: DateRangePickerProps<CalendarDate> & FieldLabel) {
  const [portal, overlayRoot] = useTimeOverlayRoot();
  return (
    <I18nProvider locale={dateLocale}>
      <AriaDateRangePicker
        {...props}
        ref={overlayRoot}
        className="alauda-temporal-field"
      >
        <Label className={compactLabel ? "sr-only" : undefined}>{label}</Label>
        <Group className="alauda-temporal-control">
          <DateSegments slot="start" />
          <span aria-hidden="true">–</span>
          <DateSegments slot="end" />
          <CalendarButton />
        </Group>
        <FieldError className="alauda-temporal-error" />
        <Popover
          className="alauda-temporal-popover alauda-calendar-popover"
          offset={8}
          UNSTABLE_portalContainer={portal}
        >
          <Dialog>
            <RangeCalendar className="alauda-calendar alauda-range-calendar">
              <CalendarContents />
            </RangeCalendar>
          </Dialog>
        </Popover>
      </AriaDateRangePicker>
    </I18nProvider>
  );
}

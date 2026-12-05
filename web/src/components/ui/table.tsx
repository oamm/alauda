import { cn } from "../../lib/utils";
import { ScrollArea } from "./scroll-area";

export function Table({
  className,
  ...props
}: React.TableHTMLAttributes<HTMLTableElement>) {
  return (
    <ScrollArea axis="horizontal" viewportClassName="alauda-table-scroll" tabIndex={0}>
      <table className={cn("alauda-table", className)} {...props} />
    </ScrollArea>
  );
}

export function TableHeader(
  props: React.HTMLAttributes<HTMLTableSectionElement>,
) {
  return <thead {...props} />;
}

export function TableBody(
  props: React.HTMLAttributes<HTMLTableSectionElement>,
) {
  return <tbody {...props} />;
}

export function TableRow(props: React.HTMLAttributes<HTMLTableRowElement>) {
  return <tr {...props} />;
}

export function TableHead({
  numeric,
  ...props
}: React.ThHTMLAttributes<HTMLTableCellElement> & { numeric?: boolean }) {
  return <th scope="col" data-numeric={numeric || undefined} {...props} />;
}

export function TableCell({
  numeric,
  ...props
}: React.TdHTMLAttributes<HTMLTableCellElement> & { numeric?: boolean }) {
  return <td data-numeric={numeric || undefined} {...props} />;
}

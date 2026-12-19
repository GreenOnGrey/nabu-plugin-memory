// The chart «Compacted voice recordings» of the usage page (FTR.NAB.MEM-0003 R8, design §3.6): the recordings of
// meetings on the left axis and their minutes on the right one, by the same days as the other charts.
import type { ChartSeries } from "@green-on-grey/ui-kit";
import type { CommUsageDay } from "../../api/types";

export function meetingsSeries(days: CommUsageDay[], labels: { records: string; minutes: string }): ChartSeries[] {
  return [
    { id: "meeting-records", label: labels.records, color: 1, kind: "bar", values: days.map((d) => d.meetings?.records ?? 0) },
    { id: "meeting-minutes", label: labels.minutes, color: 2, kind: "line", axis: "right", values: days.map((d) => d.meetings?.minutes ?? 0) },
  ];
}

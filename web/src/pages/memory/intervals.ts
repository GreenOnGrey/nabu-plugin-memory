import { useQuery } from "@tanstack/react-query";
import { api } from "../../api/client";

/** The intervals of the collection the installation offers (FTR.NAB.CMN-0003 R13): an administrator
 *  chooses the set and the default, and the interface shows only those. The built-in set is the
 *  answer while the request is on its way, so the form never flashes empty. */
export const FALLBACK_INTERVALS = ["15m", "1h", "4h", "1d"] as const;

export function useCollectIntervals(): readonly string[] {
  const q = useQuery({
    queryKey: ["memory", "intervals"],
    queryFn: () => api.get<{ availableIntervals: string[] }>("/api/v1/memory-tasks/intervals"),
    staleTime: 5 * 60_000,
  });
  return q.data?.availableIntervals?.length ? q.data.availableIntervals : FALLBACK_INTERVALS;
}

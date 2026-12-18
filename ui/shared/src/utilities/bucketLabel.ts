const pad = (n: number) => String(n).padStart(2, "0");

export function bucketLabel(granularity: string, bucket: string): string {
  const parts = /^(\d{4})-(\d{2})-(\d{2})$/.exec(bucket);
  if (!parts) return bucket;
  const [year, month, day] = [Number(parts[1]), Number(parts[2]), Number(parts[3])];
  switch (granularity) {
    case "month":
      return year + "-" + pad(month);
    case "quarter":
      return year + "-Q" + (Math.floor((month - 1) / 3) + 1);
    case "half_year":
      return year + "-H" + (month <= 6 ? 1 : 2);
    case "year":
      return String(year);
    case "week": {
      if (new Date(Date.UTC(year, month - 1, day)).getUTCDay() !== 1) return "week of " + bucket;
      const thursday = new Date(Date.UTC(year, month - 1, day + 3));
      const isoYear = thursday.getUTCFullYear();
      const week = Math.floor((thursday.getTime() - Date.UTC(isoYear, 0, 1)) / 86_400_000 / 7) + 1;
      return isoYear + "-W" + pad(week);
    }
    default:
      return bucket;
  }
}

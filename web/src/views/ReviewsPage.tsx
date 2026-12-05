import { t } from "../i18n";
import { ReviewSharePanel } from "../sharing/ReviewShareDialog";
import { EASE, IconButton } from "../ui/atoms";

export function ReviewsPage({
  selectedId,
  onToggleSidebar,
}: {
  selectedId?: string;
  onToggleSidebar: () => void;
}) {
  return (
    <div className="flex h-full flex-col">
      <header className="flex h-14 shrink-0 items-center gap-2 border-b border-line px-3 sm:px-4">
        <IconButton icon="sidebar" label={t("app.sidebar")} onClick={onToggleSidebar} className="lg:hidden" />
        <h1 className="min-w-0 flex-1 truncate text-[14px] font-semibold text-ink">
          {t("review-sharing.nav_title")}
        </h1>
      </header>
      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto max-w-[820px] px-5 py-6 sm:px-8" style={{ animation: `fade-up 240ms ${EASE} both` }}>
          <ReviewSharePanel key={selectedId ?? "list"} inline initialReviewId={selectedId} />
        </div>
      </div>
    </div>
  );
}

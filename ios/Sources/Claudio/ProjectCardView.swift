import ClaudioCore
import SwiftUI

/// Proposal C — Lifecycle Track + Inner Slide.
///
/// Renders one project cluster (or standalone task/question/review) card:
/// 1. Anchored 5-segment progress track (`Draft → Plan → Run → Deploy → Done`) across the top
/// 2. Anchored uppercase App name + stage label (spinner/error cue when placing)
/// 3. Anchored Project name (or muted italic `Standalone task`)
/// 4. Horizontally swipeable white inner Task + Action slide with adjacent slide peeking in,
///    page fraction (`1/3`) beside the CTA, and clickable hover `‹`/`›` chevrons on macOS.
struct ProjectCardView: View {
    var card: ProjectCard
    @Binding var selectedPageID: String?
    var isBusy: Bool
    var onCTA: (ProjectCardPage) -> Void
    var onOpenBody: (ProjectCardPage) -> Void
    var onShowInGraph: (ProjectCardPage) -> Void
    var onGiveFeedback: (ProjectFeedbackTarget) -> Void = { _ in }
    var onSecondaryAction: (TaskAction, ClaudioTask) -> Void

    @Environment(\.colorScheme) private var colorScheme
    #if os(macOS)
    @State private var isHovering = false
    #endif

    private var activePage: ProjectCardPage? {
        card.resolvedPage(selected: selectedPageID) ?? card.pages.first
    }

    private var activeIndex: Int {
        card.resolvedPageIndex(selected: selectedPageID) ?? 0
    }

    private var scrollPositionBinding: Binding<String?> {
        Binding(
            get: { card.resolvedPageID(selected: selectedPageID) },
            set: { newValue in
                // Ignore transient nil reports during layout/resize so the user's page stays pinned.
                guard let newValue, newValue != selectedPageID else { return }
                selectedPageID = newValue
            }
        )
    }

    var body: some View {
        if let page = activePage {
            let stageColor = page.stage.color

            VStack(alignment: .leading, spacing: 8) {
                pageAdjustable(anchoredHeader(for: page))
                innerCarousel
            }
            .padding(.top, 10)
            .padding(.bottom, 10)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
            .background(
                RoundedRectangle(cornerRadius: 16, style: .continuous)
                    .fill(stageColor.outerFill(colorScheme: colorScheme))
            )
            .overlay {
                outerBorder(for: page)
            }
            .clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
            .opacity(page.cardOpacity)
            // Padding and gaps open the page too; buttons and the slides take precedence.
            .contentShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
            .onTapGesture { onOpenBody(page) }
            .animation(.snappy(duration: 0.22), value: page.id)
            .animation(.snappy(duration: 0.22), value: page.cardOpacity)
            #if os(macOS)
            .onHover { hovering in
                withAnimation(.easeInOut(duration: 0.15)) {
                    isHovering = hovering
                }
            }
            #endif
            .contextMenu {
                cardContextMenu(for: page)
            }
            .accessibilityElement(children: .contain)
        }
    }

    /// Lets VoiceOver step through the pages from the header of a multi-page card.
    @ViewBuilder
    private func pageAdjustable(_ header: some View) -> some View {
        if card.isMultiPage {
            header
                .accessibilityValue("Page \(activeIndex + 1) of \(card.pages.count)")
                .accessibilityAdjustableAction { direction in
                    switch direction {
                    case .increment: stepPage(by: 1)
                    case .decrement: stepPage(by: -1)
                    @unknown default: break
                    }
                }
        } else {
            header
        }
    }

    // MARK: - Outer Border

    @ViewBuilder
    private func outerBorder(for page: ProjectCardPage) -> some View {
        let borderColor = page.stage.color.outerBorder(colorScheme: colorScheme)
        if page.isDashedBorder {
            RoundedRectangle(cornerRadius: 16, style: .continuous)
                .strokeBorder(
                    borderColor,
                    style: StrokeStyle(lineWidth: 1.25, dash: [4, 3])
                )
        } else {
            RoundedRectangle(cornerRadius: 16, style: .continuous)
                .strokeBorder(borderColor, lineWidth: 1)
        }
    }

    // MARK: - Anchored Header (Track + App/Stage + Project Title)

    private func anchoredHeader(for page: ProjectCardPage) -> some View {
        Button {
            onOpenBody(page)
        } label: {
            VStack(alignment: .leading, spacing: 6) {
                ProjectTrackBar(segments: page.trackSegments)

                HStack(alignment: .firstTextBaseline, spacing: 4) {
                    Text(card.appName.uppercased())
                        .font(.caption2.weight(.semibold))
                        .tracking(0.35)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .padding(.horizontal, 5)
                        .padding(.vertical, 1)
                        .background(
                            ProjectCardPalette.innerSlideBackground.opacity(0.7),
                            in: RoundedRectangle(cornerRadius: 5, style: .continuous)
                        )
                    Spacer(minLength: 4)
                    stageCue(for: page)
                }

                if let projectTitle = card.projectTitle {
                    Text(projectTitle)
                        .font(.subheadline.weight(.bold))
                        .foregroundStyle(.primary)
                        .lineLimit(2, reservesSpace: true)
                        .multilineTextAlignment(.leading)
                        .fixedSize(horizontal: false, vertical: true)
                } else {
                    Text(ProjectCard.standaloneLabel)
                        .font(.subheadline.weight(.semibold).italic())
                        .foregroundStyle(.secondary)
                        .lineLimit(2, reservesSpace: true)
                }
            }
            .padding(.horizontal, 10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }

    @ViewBuilder
    private func stageCue(for page: ProjectCardPage) -> some View {
        HStack(spacing: 3) {
            if page.orchestratorError != nil {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(.caption2)
                    .foregroundStyle(.orange)
                    .accessibilityLabel("Orchestrator error")
            }
            if page.usesProgressSpinner {
                ProgressView()
                    .controlSize(.mini)
                    .scaleEffect(0.75)
            }
            Text(page.stageLabel)
                .font(.caption2.weight(.semibold))
                .foregroundStyle(page.stage.color.stageLabelColor)
                .lineLimit(1)
                .fixedSize(horizontal: true, vertical: false)
        }
    }

    // MARK: - Inner Peeking Slide Carousel

    private var innerCarousel: some View {
        // The container length already excludes the 10 pt side insets, so a lone slide takes all
        // of it; 12 pt less leaves (with the 8 pt spacing) a 14 pt peek of the next slide.
        let peekReduction: CGFloat = card.isMultiPage ? 12 : 0

        return ScrollViewReader { proxy in
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(alignment: .top, spacing: 8) {
                    ForEach(Array(card.pages.enumerated()), id: \.element.id) { index, page in
                        innerSlide(page, index: index)
                            .containerRelativeFrame(.horizontal) { length, _ in
                                max(120, length - peekReduction)
                            }
                            // A tap on the peeking neighbor must not fire its CTA.
                            .allowsHitTesting(page.id == activePage?.id)
                            .id(page.id)
                    }
                }
                .scrollTargetLayout()
                .fixedSize(horizontal: false, vertical: true)
            }
            .scrollTargetBehavior(.viewAligned)
            .scrollPosition(id: scrollPositionBinding, anchor: .center)
            .safeAreaPadding(.horizontal, 10)
            .scrollDisabled(!card.isMultiPage)
            // `scrollPosition` scrolls only when the selected ID changes. A selected page that moves
            // (its task got stuck and went first) or a card created with a later page selected
            // keeps its ID, so center the slide here or the header and the slide disagree.
            .onAppear { centerActivePage(proxy) }
            .onChange(of: card.pages.map(\.id)) {
                withAnimation(.snappy(duration: 0.25)) { centerActivePage(proxy) }
            }
        }
        .overlay {
            if card.isMultiPage {
                carouselEdgeChevrons
            }
        }
    }

    private func centerActivePage(_ proxy: ScrollViewProxy) {
        guard card.isMultiPage, let id = activePage?.id else { return }
        proxy.scrollTo(id, anchor: .center)
    }

    private func innerSlide(_ page: ProjectCardPage, index: Int) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            // Tapping the slide body above the CTA pushes this page's detail screen.
            Button {
                onOpenBody(page)
            } label: {
                VStack(alignment: .leading, spacing: 5) {
                    Text(page.title)
                        .font(.caption)
                        .foregroundStyle(.primary)
                        .lineLimit(3, reservesSpace: true)
                        .multilineTextAlignment(.leading)
                        .frame(maxWidth: .infinity, alignment: .leading)

                    if page.isForced {
                        Text(TaskDisplay.forcedText)
                            .font(.caption2.weight(.semibold))
                            .foregroundStyle(ProjectCardColor.blue.stageLabelColor)
                            .padding(.horizontal, 6)
                            .padding(.vertical, 2)
                            .background(Color.blue.opacity(0.14), in: Capsule())
                    }

                    if let error = page.orchestratorError {
                        Label(error, systemImage: "exclamationmark.triangle.fill")
                            .font(.caption2)
                            .foregroundStyle(ProjectCardColor.orange.stageLabelColor)
                            .lineLimit(2)
                    }

                    Spacer(minLength: 6)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)

            HStack(alignment: .center, spacing: 6) {
                ctaButton(for: page)
                if card.isMultiPage {
                    Text("\(index + 1)/\(card.pages.count)")
                        .font(.caption2.monospacedDigit())
                        .foregroundStyle(.secondary)
                        .fixedSize()
                        .accessibilityLabel("Page \(index + 1) of \(card.pages.count)")
                }
            }
        }
        .padding(10)
        .frame(minHeight: 112, maxHeight: .infinity, alignment: .top)
        .background(
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .fill(ProjectCardPalette.innerSlideBackground)
        )
        .overlay {
            RoundedRectangle(cornerRadius: 12, style: .continuous)
                .strokeBorder(ProjectCardPalette.innerSlideBorder(colorScheme: colorScheme), lineWidth: 1)
        }
        .shadow(color: .black.opacity(colorScheme == .dark ? 0.22 : 0.05), radius: 2, y: 1)
        .contentShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
        .onTapGesture {
            // A disabled CTA lets its taps through, so ignore them while busy.
            guard !isBusy else { return }
            onOpenBody(page)
        }
    }

    // MARK: - CTA Button

    private func ctaButton(for page: ProjectCardPage) -> some View {
        let isProminent: Bool
        let backgroundColor: Color
        let foregroundColor: Color
        let borderColor: Color

        switch page.cta.emphasis {
        case .prominent(let token):
            isProminent = true
            backgroundColor = token.swiftUIColor
            foregroundColor = .white
            borderColor = .clear
        case .secondary:
            isProminent = false
            backgroundColor = ProjectCardPalette.secondaryButtonFill(colorScheme: colorScheme)
            foregroundColor = .primary
            borderColor = ProjectCardPalette.secondaryButtonBorder(colorScheme: colorScheme)
        }

        return Button {
            onCTA(page)
        } label: {
            HStack(spacing: 4) {
                if isBusy {
                    ProgressView()
                        .controlSize(.mini)
                        .tint(isProminent ? .white : .secondary)
                }
                Text(page.cta.title)
                    .font(.caption.weight(.semibold))
                    .lineLimit(1)
                    .minimumScaleFactor(0.8)
            }
            .foregroundStyle(foregroundColor)
            .frame(maxWidth: .infinity)
            .padding(.horizontal, 8)
            .padding(.vertical, 7)
            .background(
                RoundedRectangle(cornerRadius: 9, style: .continuous)
                    .fill(backgroundColor)
            )
            .overlay {
                if !isProminent {
                    RoundedRectangle(cornerRadius: 9, style: .continuous)
                        .strokeBorder(borderColor, lineWidth: 1)
                }
            }
            .contentShape(RoundedRectangle(cornerRadius: 9, style: .continuous))
        }
        .buttonStyle(.plain)
        .disabled(isBusy)
        .opacity(isBusy ? 0.7 : 1)
    }

    // MARK: - Peeking Edge Cues & Mac Hover Chevrons

    @ViewBuilder
    private var carouselEdgeChevrons: some View {
        let canStepBack = activeIndex > 0
        let canStepForward = activeIndex < card.pages.count - 1

        #if os(macOS)
        HStack {
            if canStepBack {
                macChevronButton(systemImage: "chevron.left", label: "Previous card page") {
                    stepPage(by: -1)
                }
            }
            Spacer(minLength: 0)
            if canStepForward {
                macChevronButton(systemImage: "chevron.right", label: "Next card page") {
                    stepPage(by: 1)
                }
            }
        }
        .padding(.horizontal, 3)
        .opacity(isHovering ? 1 : 0.45)
        #else
        HStack {
            if canStepBack {
                Image(systemName: "chevron.left")
                    .font(.system(size: 9, weight: .semibold))
                    .foregroundStyle(.secondary.opacity(0.65))
                    .padding(.leading, 2)
            }
            Spacer(minLength: 0)
            if canStepForward {
                Image(systemName: "chevron.right")
                    .font(.system(size: 9, weight: .semibold))
                    .foregroundStyle(.secondary.opacity(0.65))
                    .padding(.trailing, 2)
            }
        }
        .allowsHitTesting(false)
        .accessibilityHidden(true)
        #endif
    }

    #if os(macOS)
    private func macChevronButton(
        systemImage: String,
        label: String,
        action: @escaping () -> Void
    ) -> some View {
        Button(action: action) {
            Image(systemName: systemImage)
                .font(.caption2.weight(.bold))
                .foregroundStyle(.primary)
                .frame(width: 22, height: 22)
                .background(
                    Circle()
                        .fill(ProjectCardPalette.hoverChevronBackground(colorScheme: colorScheme))
                        .shadow(color: .black.opacity(0.16), radius: 2, y: 1)
                )
        }
        .buttonStyle(.plain)
        .help(label)
        .accessibilityLabel(label)
    }
    #endif

    private func stepPage(by delta: Int) {
        let next = activeIndex + delta
        guard card.pages.indices.contains(next) else { return }
        withAnimation(.snappy(duration: 0.25)) {
            selectedPageID = card.pages[next].id
        }
    }

    // MARK: - Context Menu (Long-Press on iOS, Right-Click on Mac)

    @ViewBuilder
    private func cardContextMenu(for page: ProjectCardPage) -> some View {
        if let target = card.feedbackTarget {
            Button {
                onGiveFeedback(target)
            } label: {
                Label("Give feedback", systemImage: "text.bubble")
            }
        }

        if !card.app.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            Button {
                onShowInGraph(page)
            } label: {
                Label("Show in app graph", systemImage: "point.3.connected.trianglepath.dotted")
            }
        }

        if let session = page.tmuxSession {
            Button {
                copySessionName(session)
            } label: {
                Label("Copy session", systemImage: "doc.on.doc")
            }
        }

        if let task = page.task, !page.secondaryActions.isEmpty {
            Divider()
            ForEach(page.secondaryActions) { action in
                Button(
                    TaskStatusText.label(action.trigger),
                    role: action.isDestructive ? .destructive : nil
                ) {
                    onSecondaryAction(action, task)
                }
            }
        }
    }
}

/// Proposal C's 5-segment horizontal lifecycle progress track (`Draft`, `Plan`, `Run`, `Deploy`, `Done`).
/// Completed milestones fill green, the active milestone uses the active page's stage color, and
/// upcoming milestones remain muted gray.
struct ProjectTrackBar: View {
    var segments: [ProjectTrackSegment]

    @Environment(\.colorScheme) private var colorScheme

    var body: some View {
        HStack(spacing: 4) {
            ForEach(segments) { segment in
                Capsule()
                    .fill(fillColor(for: segment.state))
                    .frame(maxWidth: .infinity)
                    .frame(height: 4)
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilitySummary)
    }

    private func fillColor(for state: ProjectTrackSegment.State) -> Color {
        switch state {
        case .completed:
            return .green
        case .active(let token):
            return token.swiftUIColor
        case .pending:
            return ProjectCardPalette.pendingTrackFill(colorScheme: colorScheme)
        }
    }

    private var accessibilitySummary: String {
        if let current = segments.first(where: {
            if case .active = $0.state { return true }
            return false
        }) {
            return "Lifecycle step: \(current.step.title)"
        }
        return "Lifecycle progress"
    }
}

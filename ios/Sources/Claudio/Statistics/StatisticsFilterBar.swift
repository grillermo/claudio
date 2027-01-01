import SwiftUI
import ClaudioCore

/// The range picker and the app, project, agent, model and loop chips. Each chip is a menu with "All".
struct StatisticsFilterBar: View {
    @Environment(InboxStore.self) private var store
    @Bindable var model: StatisticsModel

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Picker("Range", selection: $model.filters.range) {
                ForEach(StatsRange.allCases, id: \.self) { Text($0.title).tag($0) }
            }
            .pickerStyle(.segmented)

            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    chip("App", selected: model.filters.app, options: store.apps.map(\.app).sorted().map(Option.init)) { model.selectApp($0) }
                    if model.filters.app != nil, !model.projects.isEmpty {
                        // Keyed by id: two projects can share a title.
                        chip("Project", selected: model.filters.projectID.map(String.init),
                             options: model.projects.map { Option(id: String($0.id), title: $0.title) }) { id in
                            model.filters.projectID = id.flatMap { Int64($0) }
                        }
                    }
                    chip("Agent", selected: model.filters.agent,
                         options: StatsFilters.agents.map { Option(id: $0, title: StatsFormat.agentName($0)) }) { model.filters.agent = $0 }
                    chip("Model", selected: model.filters.model, options: model.knownModels.map(Option.init)) { model.filters.model = $0 }
                    if !model.knownLoops.isEmpty {
                        chip("Loop", selected: model.filters.loop?.queryValue, options: loopOptions) { value in
                            model.filters.loop = value.flatMap(StatsLoopFilter.init(queryValue:))
                        }
                    }
                    if model.filters.hasFilters {
                        Button("Clear") { model.filters = model.filters.cleared() }
                            .font(.footnote)
                    }
                }
            }
        }
        .listRowInsets(EdgeInsets(top: 8, leading: 16, bottom: 8, trailing: 16))
    }

    private var loopOptions: [Option] {
        let labels = StatsLoopDisplay.labels(model.knownLoops)
        return [Option(id: StatsLoopFilter.anyLoop.queryValue, title: "Any loop"),
                Option(id: StatsLoopFilter.noLoop.queryValue, title: "No loop")]
            + model.knownLoops.map { Option(id: StatsLoopFilter.loop($0.id).queryValue, title: labels[$0.id] ?? $0.name) }
    }

    private struct Option: Identifiable {
        let id: String
        let title: String
        init(id: String, title: String) { self.id = id; self.title = title }
        init(_ value: String) { self.init(id: value, title: value) }
    }

    private func chip(_ title: String, selected: String?, options: [Option], select: @escaping (String?) -> Void) -> some View {
        let value = options.first { $0.id == selected }?.title
        return Menu {
            Button("All") { select(nil) }
            ForEach(options) { option in
                Button {
                    select(option.id)
                } label: {
                    if option.id == selected { Label(option.title, systemImage: "checkmark") } else { Text(option.title) }
                }
            }
        } label: {
            HStack(spacing: 4) {
                Text(value ?? title)
                Image(systemName: "chevron.down").font(.caption2)
            }
            .font(.footnote)
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .background(selected == nil ? Color.secondary.opacity(0.15) : Color.accentColor.opacity(0.25), in: Capsule())
        }
        .disabled(options.isEmpty)
    }
}

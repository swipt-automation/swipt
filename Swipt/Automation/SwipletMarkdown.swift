internal import ExpoModulesCore
internal import ExpoUI
import MarkdownView
import SwiftUI
import UIKit

nonisolated final class SwipletMarkdownProps: UIBaseViewProps {
    @Field var text: String = ""
}

struct SwipletMarkdownView: ExpoSwiftUI.View {
    @ObservedObject var props: SwipletMarkdownProps

    init(props: SwipletMarkdownProps) {
        self.props = props
    }

    var body: some View {
        SwipletMarkdownRepresentable(text: props.text)
    }
}

private struct SwipletMarkdownRepresentable: UIViewRepresentable {
    let text: String

    final class Coordinator {
        var text: String?
    }

    func makeCoordinator() -> Coordinator {
        Coordinator()
    }

    func makeUIView(context: Context) -> MarkdownTextView {
        MarkdownTextView()
    }

    func updateUIView(_ view: MarkdownTextView, context: Context) {
        let openURL = context.environment.openURL
        view.linkHandler = { link, _, _ in
            switch link {
            case let .url(url):
                openURL(url)
            case let .string(string):
                if let url = URL(string: string) {
                    openURL(url)
                }
            }
        }
        if context.coordinator.text != text {
            context.coordinator.text = text
            var theme = MarkdownTheme()
            theme.colors.highlight = .link
            theme.colors.emphasis = .label
            theme.colors.selectionBackground = .tintColor.withAlphaComponent(0.2)
            view.setContentImmediately(MarkdownContent(markdown: text, theme: theme), theme: theme)
        }
    }

    func sizeThatFits(_ proposal: ProposedViewSize, uiView: MarkdownTextView, context: Context) -> CGSize? {
        guard let width = proposal.width, width > 0, width.isFinite else {
            return nil
        }
        return CGSize(width: width, height: ceil(uiView.boundingSize(for: width).height))
    }
}

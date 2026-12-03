/// How wide the columns of a table are set when they share a line of
/// limited width.
public enum TableColumns {
    /// natural: what each column takes with nothing wrapped. least: the
    /// narrowest each can be set, its longest word. room: what the columns
    /// share, the space between them taken out.
    ///
    /// A table that fits keeps its own widths. One that does not gives every
    /// column its longest word and shares what is left by how much more each
    /// would take, so short columns stay whole and long ones wrap. When even
    /// the longest words do not fit, the room is shared by them.
    public static func widths(natural: [Double], least: [Double], room: Double) -> [Double] {
        guard natural.reduce(0, +) > room else { return natural }
        // A column is never set wider than its text; one without a measured
        // word is taken as its text.
        let least = natural.indices.map { $0 < least.count ? min(least[$0], natural[$0]) : natural[$0] }
        let floor = least.reduce(0, +)
        guard floor < room else {
            return least.map { floor > 0 ? $0 * room / floor : 0 }
        }
        let wanted = natural.indices.map { natural[$0] - least[$0] }
        let spare = (room - floor) / wanted.reduce(0, +)
        return natural.indices.map { least[$0] + wanted[$0] * spare }
    }
}

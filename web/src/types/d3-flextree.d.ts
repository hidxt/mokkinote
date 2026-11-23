declare module "d3-flextree" {
  export interface FlexNode<T> {
    data: T;
    x: number;
    y: number;
    xSize: number;
    ySize: number;
    children?: Array<FlexNode<T>>;
    parent: FlexNode<T> | null;
    depth: number;
    descendants(): Array<FlexNode<T>>;
    each(callback: (node: FlexNode<T>) => void): this;
    links(): Array<{ source: FlexNode<T>; target: FlexNode<T> }>;
  }

  export interface FlextreeLayout<T> {
    (root: FlexNode<T>): FlexNode<T>;
    hierarchy(data: T, children?: (d: T) => Iterable<T> | null | undefined): FlexNode<T>;
    nodeSize(accessor: (node: FlexNode<T>) => [number, number]): this;
    spacing(accessor: number | ((a: FlexNode<T>, b: FlexNode<T>) => number)): this;
  }

  export function flextree<T = unknown>(options?: {
    nodeSize?: (node: FlexNode<T>) => [number, number];
    spacing?: number | ((a: FlexNode<T>, b: FlexNode<T>) => number);
  }): FlextreeLayout<T>;
}

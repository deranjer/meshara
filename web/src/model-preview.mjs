import { Matrix4 } from 'three'

const triangleLimit = 600_000
const vertexLimit = 1_800_000
const binaryLimit = 32 << 20

function geometryOnlyGLB(buffer) {
  const header = new DataView(buffer)
  if (buffer.byteLength < 20 || header.getUint32(0, true) !== 0x46546c67 ||
      header.getUint32(4, true) !== 2 || header.getUint32(8, true) !== buffer.byteLength ||
      header.getUint32(16, true) !== 0x4e4f534a) {
    throw new Error('Expected a binary glTF 2.0 file.')
  }
  const jsonLength = header.getUint32(12, true)
  if (jsonLength > 4 << 20 || jsonLength > buffer.byteLength - 20) throw new Error('Invalid GLB metadata.')
  const doc = JSON.parse(new TextDecoder().decode(new Uint8Array(buffer, 20, jsonLength)))
  if ([...(doc.buffers || []), ...(doc.images || [])].some((entry) => typeof entry.uri === 'string')) {
    throw new Error('GLB previews require all buffers and images to be embedded.')
  }
  let accessorItems = 0
  for (const accessor of doc.accessors || []) {
    accessorItems += accessor.count
    if (!Number.isSafeInteger(accessor.count) || accessor.count < 0 || accessorItems > vertexLimit * 8) {
      throw new Error('GLB geometry exceeds preview limits.')
    }
  }
  const nodes = doc.nodes || []
  const visited = new Set()
  const visit = (index, depth) => {
    if (!Number.isInteger(index) || !nodes[index] || visited.has(index) || depth > 64 || visited.size >= 10_000) {
      throw new Error('GLB scene exceeds preview limits or has an invalid node tree.')
    }
    visited.add(index)
    for (const child of nodes[index].children || []) visit(child, depth + 1)
  }
  const scenes = doc.scenes || []
  if (scenes.length > 32) throw new Error('GLB contains too many scenes.')
  for (const scene of scenes) {
    visited.clear()
    for (const node of scene.nodes || []) visit(node, 0)
  }
  // Meshara only displays static surfaces. Avoid decoding unused textures and
  // animation, and keep only the material's base color.
  delete doc.images
  delete doc.textures
  delete doc.samplers
  delete doc.animations
  doc.materials = (doc.materials || []).map(({ pbrMetallicRoughness }) => ({
    pbrMetallicRoughness: { baseColorFactor: pbrMetallicRoughness?.baseColorFactor },
  }))
  const json = new TextEncoder().encode(JSON.stringify(doc))
  const padded = Math.ceil(json.byteLength / 4) * 4
  const originalChunks = new Uint8Array(buffer, 20 + jsonLength)
  const output = new Uint8Array(20 + padded + originalChunks.length)
  output.set(new Uint8Array(buffer, 0, 20))
  const rewrittenHeader = new DataView(output.buffer)
  rewrittenHeader.setUint32(8, output.length, true)
  rewrittenHeader.setUint32(12, padded, true)
  output.fill(32, 20, 20 + padded)
  output.set(json, 20)
  output.set(originalChunks, 20 + padded)
  return output.buffer
}

function disposeAsset(root) {
  const geometries = new Set()
  const materials = new Set()
  const textures = new Set()
  root.traverse((node) => {
    if (node.geometry) geometries.add(node.geometry)
    for (const material of Array.isArray(node.material) ? node.material : [node.material]) {
      if (!material) continue
      materials.add(material)
      for (const entry of Object.values(material)) if (entry?.isTexture) textures.add(entry)
    }
  })
  geometries.forEach((geometry) => geometry.dispose())
  materials.forEach((material) => material.dispose())
  textures.forEach((texture) => { texture.source.data?.close?.(); texture.dispose() })
}

function extractPlate(root, glb) {
  root.updateMatrixWorld(true)
  const axes = glb ? new Matrix4().makeRotationX(Math.PI / 2).multiplyScalar(1000) : new Matrix4()
  axes.elements[15] = 1
  const meshes = []
  let triangles = 0
  let vertices = 0
  root.traverse((node) => {
    if (!node.isMesh || !node.visible) return
    if (node.isSkinnedMesh || node.isInstancedMesh || node.morphTargetInfluences?.some((value) => value !== 0)) {
      throw new Error('This model uses animation or instances that static preview does not support.')
    }
    const position = node.geometry.getAttribute('position')
    const index = node.geometry.getIndex()
    if (!position || position.count === 0) return
    const count = index?.count ?? position.count
    triangles += count / 3
    vertices += position.count
    if (count % 3 || triangles > triangleLimit || vertices > vertexLimit || meshes.length >= 5000) {
      throw new Error('Model geometry exceeds preview limits.')
    }
    const matrix = new Matrix4().multiplyMatrices(axes, node.matrixWorld).toArray()
    const positions = []
    for (let i = 0; i < position.count; i++) {
      const point = [position.getX(i), position.getY(i), position.getZ(i)]
      if (point.some((value) => !Number.isFinite(value) || Math.abs(value) > 1e12)) throw new Error('Invalid model coordinates.')
      positions.push(...point)
    }
    if (matrix.some((value) => !Number.isFinite(value) || Math.abs(value) > 1e12)) throw new Error('Invalid model placement.')
    const indices = index ? Array.from(index.array) : undefined
    if (indices?.some((value) => !Number.isInteger(value) || value < 0 || value >= position.count)) throw new Error('Invalid model indices.')
    const material = Array.isArray(node.material) ? node.material[0] : node.material
    meshes.push({ vertices: positions, indices, matrix, color: material?.color && '#' + material.color.getHexString() })
  })
  if (!meshes.length) throw new Error('No surface geometry was found.')
  return { name: 'Model', meshes }
}

export async function loadModelPreview(url, kind, signal) {
  const response = await fetch(url, { signal })
  if (!response.ok) throw new Error((await response.text()).trim() || response.statusText)
  const buffer = await response.arrayBuffer()
  if (buffer.byteLength > binaryLimit) throw new Error('Model exceeds the 32 MiB preview limit.')
  let root
  const glb = kind === 'glb'
  if (glb) {
    const geometry = geometryOnlyGLB(buffer)
    const { GLTFLoader } = await import('three/addons/loaders/GLTFLoader.js')
    signal.throwIfAborted()
    root = (await new GLTFLoader().parseAsync(geometry, '')).scene
  } else {
    const { OBJLoader } = await import('three/addons/loaders/OBJLoader.js')
    signal.throwIfAborted()
    root = new OBJLoader().parse(new TextDecoder().decode(buffer))
  }
  try {
    signal.throwIfAborted()
    return {
      plates: [extractPlate(root, glb)], units: glb ? 'mm' : 'model units', activePlate: 0,
      notice: glb ? 'Static geometry preview. Textures and animation are omitted.' : 'OBJ files use the units in which they were authored.',
    }
  } finally {
    disposeAsset(root)
  }
}

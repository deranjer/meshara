import {
  AmbientLight, Box3, BufferAttribute, BufferGeometry, DirectionalLight,
  Group, LineBasicMaterial, LineSegments, Matrix4, Mesh, MeshBasicMaterial, MeshStandardMaterial,
  PerspectiveCamera, PlaneGeometry, Scene,
  Vector3, WebGLRenderer, DoubleSide,
} from 'three'
import { OrbitControls } from 'three/addons/controls/OrbitControls.js'
import { mountMeasurement } from './measurement.mjs'

export function mountViewer(element, plate) {
  const renderer = new WebGLRenderer({ antialias: true, alpha: true })
  renderer.setPixelRatio(Math.min(devicePixelRatio, 2))
  renderer.domElement.setAttribute('aria-label', 'Interactive 3D model')
  element.appendChild(renderer.domElement)
  const scene = new Scene()
  const model = new Group()
  scene.add(model)
  scene.add(new AmbientLight(0xffffff, 1.6))
  const light = new DirectionalLight(0xffffff, 2.5)
  light.position.set(1, 2, 3)
  scene.add(light)
  let triangles = 0
  for (const item of plate.meshes) {
    const geometry = new BufferGeometry()
    geometry.setAttribute('position', new BufferAttribute(new Float32Array(item.vertices), 3))
    if (item.indices) geometry.setIndex(new BufferAttribute(new Uint32Array(item.indices), 1))
    else geometry.computeVertexNormals()
    triangles += item.indices ? item.indices.length / 3 : item.vertices.length / 9
    // Shared 3MF indices describe topology. Averaging normals across them also smooths hard edges.
    const mesh = new Mesh(geometry, new MeshStandardMaterial({
      color: item.color || '#78999c', roughness: 0.8, side: DoubleSide, flatShading: !!item.indices,
    }))
    mesh.matrixAutoUpdate = false
    mesh.matrix.copy(new Matrix4().fromArray(item.matrix))
    model.add(mesh)
  }
  const bounds = new Box3().setFromObject(model, true)
  const dimensions = bounds.getSize(new Vector3())
  const size = Math.max(0.001, dimensions.length())
  let plateGroup
  let plateBounds
  let configured = false
  const frame = () => plateBounds ? bounds.clone().union(plateBounds) : bounds
  const camera = new PerspectiveCamera(36, 1, size / 1000, size * 100)
  camera.up.set(0, 0, 1)
  const controls = new OrbitControls(camera, renderer.domElement)
  const render = () => renderer.render(scene, camera)
  const measurement = mountMeasurement(renderer.domElement, camera, model, scene, render)
  const reset = () => {
    const area = frame()
    const center = area.getCenter(new Vector3())
    const diameter = Math.max(0.001, area.getSize(new Vector3()).length())
    controls.target.copy(center)
    const fieldOfView = camera.fov * Math.PI / 180
    const aspectFactor = Math.min(1, camera.aspect)
    const distance = diameter / (2 * Math.tan(fieldOfView / 2) * aspectFactor)
    camera.position.copy(center).addScaledVector(new Vector3(1, -1, 0.9).normalize(), distance * 1.2)
    controls.update()
    render()
  }
  const clearPlate = () => {
    if (!plateGroup) return
    scene.remove(plateGroup)
    for (const item of plateGroup.children) {
      item.geometry.dispose()
      item.material.dispose()
    }
    plateGroup = undefined
    plateBounds = undefined
  }
  const setBuildPlate = (preset, dark) => {
    clearPlate()
    if (preset) {
      const { width, depth } = preset
      const center = bounds.getCenter(new Vector3())
      // A generic mesh has no printer-bed origin. Position its bed under the mesh without moving that mesh.
      const savedPlacement = plate.placed === true
      const x = savedPlacement ? 0 : center.x - width / 2
      const y = savedPlacement ? 0 : center.y - depth / 2
      const z = savedPlacement ? 0 : bounds.min.z
      const offset = Math.max(width, depth) / 50000
      plateGroup = createBuildPlate(width, depth, offset, dark)
      plateGroup.position.set(x, y, z - 2 * offset)
      plateBounds = new Box3(new Vector3(x, y, z), new Vector3(x + width, y + depth, z))
      scene.add(plateGroup)
    }
    const frameSize = Math.max(size, frame().getSize(new Vector3()).length())
    camera.near = Math.max(size / 1000, frameSize / 100000)
    camera.far = frameSize * 100
    camera.updateProjectionMatrix()
    if (!configured) {
      configured = true
      reset()
    } else render()
  }
  const resize = () => {
    const { clientWidth: width, clientHeight: height } = element
    if (!width || !height) return
    renderer.setSize(width, height)
    camera.aspect = width / height
    camera.updateProjectionMatrix()
    render()
  }
  const observer = new ResizeObserver(resize)
  observer.observe(element)
  controls.addEventListener('change', render)
  controls.listenToKeyEvents(renderer.domElement)
  renderer.domElement.tabIndex = 0
  resize()
  reset()
  return {
    dimensions: dimensions.toArray(),
    minimum: bounds.min.toArray(),
    maximum: bounds.max.toArray(),
    triangles,
    reset,
    setBuildPlate,
    measurement,
    dispose() {
      observer.disconnect()
      controls.dispose()
      measurement.dispose()
      clearPlate()
      for (const mesh of model.children) {
        mesh.geometry.dispose()
        mesh.material.dispose()
      }
      renderer.dispose()
      renderer.domElement.remove()
    },
  }
}

function createBuildPlate(width, depth, offset, dark) {
  const group = new Group()
  const surface = new Mesh(new PlaneGeometry(width, depth), new MeshBasicMaterial({ color: dark ? '#253338' : '#c4d3d6' }))
  surface.position.set(width / 2, depth / 2, 0)
  group.add(surface)

  const vertices = []
  const line = (x1, y1, x2, y2) => vertices.push(x1, y1, offset, x2, y2, offset)
  const spacing = Math.max(10, Math.ceil(Math.max(width, depth) / 1000) * 10)
  for (let x = spacing; x < width; x += spacing) line(x, 0, x, depth)
  for (let y = spacing; y < depth; y += spacing) line(0, y, width, y)
  line(0, 0, width, 0)
  line(width, 0, width, depth)
  line(width, depth, 0, depth)
  line(0, depth, 0, 0)
  const grid = new BufferGeometry()
  grid.setAttribute('position', new BufferAttribute(new Float32Array(vertices), 3))
  group.add(new LineSegments(grid, new LineBasicMaterial({ color: dark ? '#9ab3b8' : '#517076', transparent: true, opacity: 0.6 })))
  return group
}
